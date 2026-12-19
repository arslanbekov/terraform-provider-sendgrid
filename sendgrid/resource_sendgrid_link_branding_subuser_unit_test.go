package sendgrid

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// fakeSubuserLinks serves the link branding endpoints the resource calls, for
// one subuser. It holds the ID of the assigned link, 0 for none, and records
// the requests that change it or try to.
type fakeSubuserLinks struct {
	assigned int
	changes  []string
	postBody string
	username string // the username of the last subuser request

	failLookups     int    // answer this many subuser GETs with 500 first
	limitLookups    int    // answer this many subuser GETs with 429 first
	limitDeletes    int    // answer this many DELETEs with 429 first
	onLimitedDelete func() // runs when a DELETE is rate limited
	onRejectedPost  func() // runs when a POST is refused
	onAcceptedPost  func() // runs once, after the first POST that is answered with 200
	deleteStatus    int    // status of a DELETE, 204 when unset
	ignored         []int  // links whose POST is answered with 200 and assigns nothing
	rejected        []int  // links SendGrid refuses to assign
	unvalidated     []int  // links that exist but are not validated
	missing         []int  // links that do not exist
}

func (f *fakeSubuserLinks) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		f.username = r.URL.Query().Get("username")

		switch {
		case f.limitLookups > 0:
			f.limitLookups--
			w.WriteHeader(http.StatusTooManyRequests)
		case f.failLookups > 0:
			f.failLookups--
			w.WriteHeader(http.StatusInternalServerError)
		default:
			f.writeAssigned(w)
		}
	})
	mux.HandleFunc("DELETE /whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		f.username = r.URL.Query().Get("username")
		f.changes = append(f.changes, "DELETE")

		switch {
		case f.limitDeletes > 0:
			f.limitDeletes--
			w.WriteHeader(http.StatusTooManyRequests)

			if f.onLimitedDelete != nil {
				f.onLimitedDelete()
			}
		case f.deleteStatus != 0:
			w.WriteHeader(f.deleteStatus)
		default:
			f.assigned = 0
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("POST /whitelabel/links/{id}/subuser", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.postBody = string(body)
		f.changes = append(f.changes, "POST "+r.PathValue("id"))

		id := pathID(r)
		if slices.Contains(f.rejected, id) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"message":"link cannot be assigned"}]}`))

			if f.onRejectedPost != nil {
				f.onRejectedPost()
			}

			return
		}

		if !slices.Contains(f.ignored, id) {
			f.assigned = id
		}

		f.writeAssigned(w)

		if hook := f.onAcceptedPost; hook != nil {
			f.onAcceptedPost = nil

			hook()
		}
	})
	mux.HandleFunc("GET /whitelabel/links/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := pathID(r)
		if slices.Contains(f.missing, id) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))

			return
		}

		_, _ = fmt.Fprintf(w, `{"id":%d,"domain":"example.com","valid":%t}`, id, !slices.Contains(f.unvalidated, id))
	})

	return mux
}

func pathID(r *http.Request) int {
	var id int

	_, _ = fmt.Sscan(r.PathValue("id"), &id)

	return id
}

func (f *fakeSubuserLinks) writeAssigned(w http.ResponseWriter) {
	if f.assigned == 0 {
		_, _ = w.Write([]byte(`{}`))

		return
	}

	_, _ = fmt.Fprintf(w,
		`{"id":%d,"domain":"example.com","subdomain":"click","username":"team-a","valid":true}`, f.assigned)
}

// existingLinkBrandingSubuser is the resource as Terraform holds it in state
// for subuser team-a with the given link.
func existingLinkBrandingSubuser(linkID string) *schema.ResourceData {
	return resourceSendgridLinkBrandingSubuser().Data(&terraform.InstanceState{
		ID:         "team-a",
		Attributes: map[string]string{"id": "team-a", "link_id": linkID, "username": "team-a"},
	})
}

// createLinkBrandingSubuser runs Create for link 456 and subuser team-a.
func createLinkBrandingSubuser(t *testing.T, api *fakeSubuserLinks) (*schema.ResourceData, diag.Diagnostics) {
	t.Helper()

	server, config := setupMockServer(api.mux())
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	_ = d.Set("link_id", "456")
	_ = d.Set("username", "team-a")

	return d, resourceSendgridLinkBrandingSubuserCreate(context.Background(), d, config)
}

// A subuser holds one link. Create ends with the wanted link assigned whatever
// the subuser had before, and sends nothing when it is assigned already.
func TestLinkBrandingSubuserCreate(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserLinks
		changes []string
	}{
		{"no link assigned", fakeSubuserLinks{}, []string{"POST 456"}},
		{"another link assigned", fakeSubuserLinks{assigned: 999}, []string{"DELETE", "POST 456"}},
		{"wanted link already assigned", fakeSubuserLinks{assigned: 456}, nil},
		{
			"lookup is rate limited",
			fakeSubuserLinks{assigned: 999, limitLookups: 1},
			[]string{"DELETE", "POST 456"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, diags := createLinkBrandingSubuser(t, &tt.api)

			if diags.HasError() {
				t.Fatalf("Create() returned unexpected error: %v", diags)
			}
			if !slices.Equal(tt.api.changes, tt.changes) {
				t.Errorf("Create() sent %v, want %v", tt.api.changes, tt.changes)
			}
			if len(tt.changes) > 0 && tt.api.postBody != `{"username":"team-a"}` {
				t.Errorf("Create() body = %s", tt.api.postBody)
			}
			if d.Id() != "team-a" || d.Get("link_id") != "456" {
				t.Errorf("Create() ID = %q, link_id = %v", d.Id(), d.Get("link_id"))
			}
			if d.Get("domain") != "example.com" || d.Get("subdomain") != "click" || d.Get("valid") != true {
				t.Errorf("Create() unexpected computed attrs: %v %v %v", d.Get("domain"), d.Get("subdomain"), d.Get("valid"))
			}
		})
	}
}

// A failed Create leaves no resource in state, and it must not cost the subuser
// the link branding it had: nothing is removed before the new link is known to
// be assignable, and the previous link is put back when SendGrid still refuses.
func TestLinkBrandingSubuserCreate_Failures(t *testing.T) {
	tests := []struct {
		name     string
		api      fakeSubuserLinks
		setup    func(*fakeSubuserLinks)
		changes  []string
		assigned int
		message  string
	}{
		{"current assignment unknown", fakeSubuserLinks{assigned: 999, failLookups: 1}, nil, nil, 999, ""},
		{"no link assigned, request refused", fakeSubuserLinks{rejected: []int{456}}, nil, []string{"POST 456"}, 0, ""},
		{
			"request accepted, nothing assigned",
			fakeSubuserLinks{ignored: []int{456}},
			nil, []string{"POST 456"}, 0, "does not report",
		},
		{
			"new link is not validated",
			fakeSubuserLinks{assigned: 999, unvalidated: []int{456}},
			nil, nil, 999, "not validated",
		},
		{
			"new link does not exist",
			fakeSubuserLinks{assigned: 999, missing: []int{456}},
			nil, nil, 999, "which is kept",
		},
		{
			"other link cannot be taken away",
			fakeSubuserLinks{assigned: 999, deleteStatus: http.StatusForbidden},
			nil, []string{"DELETE"}, 999, "",
		},
		{
			"new link refused, previous one put back",
			fakeSubuserLinks{assigned: 999, rejected: []int{456}},
			nil, []string{"DELETE", "POST 456", "POST 999"}, 999, "link branding 999 was put back",
		},
		{
			"new link refused, previous one cannot be put back",
			fakeSubuserLinks{assigned: 999, rejected: []int{456, 999}},
			nil, []string{"DELETE", "POST 456", "POST 999"}, 0, "may be left without",
		},
		{
			// Putting the previous link back must not overwrite one assigned meanwhile.
			"new link refused, another link assigned meanwhile",
			fakeSubuserLinks{assigned: 999, rejected: []int{456}},
			func(api *fakeSubuserLinks) { api.onRejectedPost = func() { api.assigned = 777 } },
			[]string{"DELETE", "POST 456"}, 777, "cannot be assigned",
		},
		{
			// Nor is anything sent while the assignment cannot be read.
			"new link refused, assignment unknown afterwards",
			fakeSubuserLinks{assigned: 999, rejected: []int{456}},
			func(api *fakeSubuserLinks) { api.onRejectedPost = func() { api.failLookups = 1 } },
			[]string{"DELETE", "POST 456"}, 0, "may be left without",
		},
		{
			// SendGrid answers 200 and assigns nothing: the previous link is gone
			// by then, so it is put back as after a refusal.
			"new link accepted but not assigned, previous one put back",
			fakeSubuserLinks{assigned: 999, ignored: []int{456}},
			nil, []string{"DELETE", "POST 456", "POST 999"}, 999, "link branding 999 was put back",
		},
		{
			"new link accepted but not assigned, previous one cannot be put back",
			fakeSubuserLinks{assigned: 999, ignored: []int{456}, rejected: []int{999}},
			nil, []string{"DELETE", "POST 456", "POST 999"}, 0, "may be left without",
		},
		{
			// The new link may well be assigned: nothing is put back over it,
			// and the error does not say the link could not be assigned.
			"new link accepted, assignment cannot be read",
			fakeSubuserLinks{assigned: 999},
			func(api *fakeSubuserLinks) { api.onAcceptedPost = func() { api.failLookups = 1 } },
			[]string{"DELETE", "POST 456"}, 456, "the assignment cannot be read",
		},
		{
			"new link accepted, another link assigned meanwhile",
			fakeSubuserLinks{assigned: 999},
			func(api *fakeSubuserLinks) { api.onAcceptedPost = func() { api.assigned = 777 } },
			[]string{"DELETE", "POST 456"}, 777, "has link branding 777",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(&tt.api)
			}

			// SendGrid accepts the request, and what is assigned afterwards is
			// not "nothing": unreadable, or another link.
			unconfirmed := tt.api.onAcceptedPost != nil

			d, diags := createLinkBrandingSubuser(t, &tt.api)

			if !diags.HasError() {
				t.Fatal("Create() expected an error, got nil")
			}
			if !strings.Contains(diags[0].Summary+diags[0].Detail, tt.message) {
				t.Errorf("Create() error = %q, want it to mention %q", diags[0].Summary, tt.message)
			}
			// Only a link known not to be assigned is reported as not assigned.
			if text := diags[0].Summary; unconfirmed && strings.Contains(text, "could not be assigned") {
				t.Errorf("Create() error = %q, must not say the link could not be assigned", text)
			}
			if !slices.Equal(tt.api.changes, tt.changes) || tt.api.assigned != tt.assigned {
				t.Errorf("Create() sent %v and left link %d, want %v and %d",
					tt.api.changes, tt.api.assigned, tt.changes, tt.assigned)
			}
			if d.Id() != "" {
				t.Errorf("Create() should not set ID on failure, got %q", d.Id())
			}
		})
	}
}

// Changing link_id gives the subuser the new link in place. A replacement would
// remove the current link before the new one is known to be assignable.
func TestLinkBrandingSubuserUpdate(t *testing.T) {
	tests := []struct {
		name     string
		api      fakeSubuserLinks
		failed   bool
		changes  []string
		assigned int
		linkID   string // link_id left in state
	}{
		{"new link assigned", fakeSubuserLinks{assigned: 456}, false, []string{"DELETE", "POST 789"}, 789, "789"},
		{"new link already assigned", fakeSubuserLinks{assigned: 789}, false, nil, 789, "789"},
		{
			"new link is not validated",
			fakeSubuserLinks{assigned: 456, unvalidated: []int{789}},
			true, nil, 456, "456",
		},
		{
			"new link refused, previous one put back",
			fakeSubuserLinks{assigned: 456, rejected: []int{789}},
			true, []string{"DELETE", "POST 789", "POST 456"}, 456, "456",
		},
		{
			"new link accepted but not assigned, previous one put back",
			fakeSubuserLinks{assigned: 456, ignored: []int{789}},
			true, []string{"DELETE", "POST 789", "POST 456"}, 456, "456",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux())
			defer server.Close()

			d := existingLinkBrandingSubuser("456")
			_ = d.Set("link_id", "789")

			diags := resourceSendgridLinkBrandingSubuserUpdate(context.Background(), d, config)

			if diags.HasError() != tt.failed {
				t.Fatalf("Update() error = %v, want failure: %t", diags, tt.failed)
			}
			if !slices.Equal(tt.api.changes, tt.changes) || tt.api.assigned != tt.assigned {
				t.Errorf("Update() sent %v and left link %d, want %v and %d",
					tt.api.changes, tt.api.assigned, tt.changes, tt.assigned)
			}
			if state := d.State(); state == nil || state.ID != "team-a" || state.Attributes["link_id"] != tt.linkID {
				t.Errorf("Update() left state %+v, want link_id %s", state, tt.linkID)
			}
		})
	}
}

func TestLinkBrandingSubuserRead(t *testing.T) {
	tests := []struct {
		name string
		api  fakeSubuserLinks
	}{
		{"assigned link", fakeSubuserLinks{assigned: 456}},
		{"rate limited", fakeSubuserLinks{assigned: 456, limitLookups: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux())
			defer server.Close()

			d := existingLinkBrandingSubuser("456")
			diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

			if len(diags) != 0 {
				t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
			}
			if tt.api.username != "team-a" {
				t.Errorf("Read() queried username %q, want %q", tt.api.username, "team-a")
			}
			if d.Id() != "team-a" || d.Get("link_id") != "456" || d.Get("username") != "team-a" ||
				d.Get("domain") != "example.com" || d.Get("valid") != true {
				t.Errorf("Read() ID=%q link_id=%v username=%v domain=%v valid=%v",
					d.Id(), d.Get("link_id"), d.Get("username"), d.Get("domain"), d.Get("valid"))
			}
		})
	}
}

// Terraform refreshes before it destroys. A subuser given another link outside
// Terraform no longer has the association this resource manages, so Read must
// drop it from state: the destroy then has nothing to take away.
func TestLinkBrandingSubuserRead_AnotherLinkAssigned(t *testing.T) {
	api := &fakeSubuserLinks{assigned: 999}
	server, config := setupMockServer(api.mux())
	defer server.Close()

	d := existingLinkBrandingSubuser("456")
	diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Id() != "" {
		t.Errorf("Read() should drop the resource from state, ID = %q", d.Id())
	}
	if len(diags) != 1 || diags[0].Severity != diag.Warning ||
		!strings.Contains(diags[0].Detail, "999") || !strings.Contains(diags[0].Detail, "456") {
		t.Errorf("Read() should warn which link is assigned and which one it managed, got %+v", diags)
	}
	if api.assigned != 999 || len(api.changes) != 0 {
		t.Errorf("Read() must leave the other link assigned, sent %v", api.changes)
	}
}

func TestLinkBrandingSubuserRead_Gone(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"not found", http.StatusNotFound, `{"errors":[{"message":"not found"}]}`},
		{"no link assigned", http.StatusOK, `{}`},
		{"empty body", http.StatusOK, ``},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})

			server, config := setupMockServer(mux)
			defer server.Close()

			d := existingLinkBrandingSubuser("456")
			diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

			if len(diags) != 0 {
				t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
			}
			if d.Id() != "" {
				t.Errorf("Read() should clear ID, got: %s", d.Id())
			}
		})
	}
}

func TestLinkBrandingSubuserRead_ServerError(t *testing.T) {
	api := &fakeSubuserLinks{assigned: 456, failLookups: 1}
	server, config := setupMockServer(api.mux())
	defer server.Close()

	d := existingLinkBrandingSubuser("456")
	diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

	if !diags.HasError() {
		t.Fatal("Read() expected error for 500, got nil")
	}
	if d.Id() != "team-a" {
		t.Errorf("Read() must keep the resource when the assignment cannot be read, ID = %q", d.Id())
	}
}

// An import by "linkID/username" names the link the subuser is expected to
// have; the bare username takes whichever is assigned.
func TestLinkBrandingSubuserImport(t *testing.T) {
	tests := []struct {
		name     string
		importID string
		assigned int
		id       string // ID after the import, "" when there is nothing to import
		username string // the username the API is asked about
	}{
		{"by username", "team-a", 456, "team-a", "team-a"},
		{"by link and username", "456/team-a", 456, "team-a", "team-a"},
		{"by another link than the subuser has", "999/team-a", 456, "", "team-a"},
		{"subuser without a link", "team-a", 0, "", "team-a"},
		{"username with a slash", "team/a", 456, "team/a", "team/a"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeSubuserLinks{assigned: tt.assigned}
			server, config := setupMockServer(api.mux())
			defer server.Close()

			d := resourceSendgridLinkBrandingSubuser().TestResourceData()
			d.SetId(tt.importID)

			imported, err := resourceSendgridLinkBrandingSubuserImport(context.Background(), d, config)
			if err != nil || len(imported) != 1 {
				t.Fatalf("Import() = %v, %v", imported, err)
			}

			diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), imported[0], config)

			if diags.HasError() {
				t.Fatalf("Read() returned unexpected error: %v", diags)
			}
			if api.username != tt.username {
				t.Errorf("Read() queried username %q, want %q", api.username, tt.username)
			}
			if d.Id() != tt.id {
				t.Errorf("import left ID %q, want %q", d.Id(), tt.id)
			}
			if tt.id != "" && (d.Get("link_id") != "456" || d.Get("username") != tt.username) {
				t.Errorf("import left link_id=%v username=%v", d.Get("link_id"), d.Get("username"))
			}
		})
	}
}

// SendGrid disassociates by username alone, so Delete removes the link only
// while it is still the one this resource assigned.
func TestLinkBrandingSubuserDelete(t *testing.T) {
	reassign := func(api *fakeSubuserLinks) { api.onLimitedDelete = func() { api.assigned = 999 } }

	tests := []struct {
		name     string
		api      fakeSubuserLinks
		setup    func(*fakeSubuserLinks)
		changes  []string
		assigned int
	}{
		{"own link", fakeSubuserLinks{assigned: 456}, nil, []string{"DELETE"}, 0},
		{"another link since the last refresh", fakeSubuserLinks{assigned: 999}, nil, nil, 999},
		{"no link", fakeSubuserLinks{}, nil, nil, 0},
		{"lookup is rate limited", fakeSubuserLinks{assigned: 456, limitLookups: 1}, nil, []string{"DELETE"}, 0},
		{"removal is rate limited", fakeSubuserLinks{assigned: 456, limitDeletes: 1}, nil, []string{"DELETE", "DELETE"}, 0},
		{
			// The retry must look again: the link assigned while waiting is not this resource's.
			"another link assigned while the removal waits for the rate limit",
			fakeSubuserLinks{assigned: 456, limitDeletes: 1}, reassign, []string{"DELETE"}, 999,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(&tt.api)
			}

			server, config := setupMockServer(tt.api.mux())
			defer server.Close()

			d := existingLinkBrandingSubuser("456")
			diags := resourceSendgridLinkBrandingSubuserDelete(context.Background(), d, config)

			if diags.HasError() {
				t.Fatalf("Delete() returned unexpected error: %v", diags)
			}
			if !slices.Equal(tt.api.changes, tt.changes) || tt.api.assigned != tt.assigned {
				t.Errorf("Delete() sent %v and left link %d, want %v and %d",
					tt.api.changes, tt.api.assigned, tt.changes, tt.assigned)
			}
			if tt.api.username != "team-a" {
				t.Errorf("Delete() queried username %q, want %q", tt.api.username, "team-a")
			}
		})
	}
}

func TestLinkBrandingSubuserDelete_AlreadyGone(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"not found", http.StatusNotFound, `{"errors":[{"message":"not found"}]}`},
		{"empty body", http.StatusOK, ``},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					t.Error("Delete() has nothing to disassociate")
				}

				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})

			server, config := setupMockServer(mux)
			defer server.Close()

			d := existingLinkBrandingSubuser("456")

			if diags := resourceSendgridLinkBrandingSubuserDelete(context.Background(), d, config); diags.HasError() {
				t.Fatalf("Delete() returned unexpected error: %v", diags)
			}
		})
	}
}

func TestLinkBrandingSubuserDelete_Errors(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserLinks
		changes []string
	}{
		{"read fails", fakeSubuserLinks{assigned: 456, failLookups: 1}, nil},
		{"disassociation fails", fakeSubuserLinks{assigned: 456, deleteStatus: http.StatusForbidden}, []string{"DELETE"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux())
			defer server.Close()

			d := existingLinkBrandingSubuser("456")
			diags := resourceSendgridLinkBrandingSubuserDelete(context.Background(), d, config)

			if !diags.HasError() {
				t.Fatal("Delete() expected an error, got nil")
			}
			if !slices.Equal(tt.api.changes, tt.changes) || tt.api.assigned != 456 {
				t.Errorf("Delete() sent %v and left link %d", tt.api.changes, tt.api.assigned)
			}
		})
	}
}

func TestLinkBrandingSubuserResourceSchema(t *testing.T) {
	r := resourceSendgridLinkBrandingSubuser()

	if s := r.Schema["link_id"]; s == nil || !s.Required || s.ForceNew {
		t.Errorf("link_id should be Required and change in place: %+v", s)
	}
	if s := r.Schema["username"]; s == nil || !s.Required || !s.ForceNew {
		t.Errorf("username should be Required and ForceNew: %+v", s)
	}

	for _, field := range []string{"domain", "subdomain", "valid"} {
		s := r.Schema[field]
		if s == nil || !s.Computed {
			t.Errorf("%s should be Computed: %+v", field, s)
		}
	}

	if r.UpdateContext == nil {
		t.Error("resource should update link_id in place")
	}
	if r.Importer == nil {
		t.Error("resource should support import")
	}

	if Provider().ResourcesMap["sendgrid_link_branding_subuser"] == nil {
		t.Error("sendgrid_link_branding_subuser is not registered in the provider")
	}
}

// IDs are compared as strings, so only the form SendGrid itself returns may pass.
func TestLinkBrandingSubuserResourceSchema_Validation(t *testing.T) {
	r := resourceSendgridLinkBrandingSubuser()

	for value, valid := range map[string]bool{
		"123": true, "9": true, "000123": false, "0": false, "-123": false, "invalid": false, "12 3": false, "": false,
	} {
		_, errs := r.Schema["link_id"].ValidateFunc(value, "link_id")
		if (len(errs) == 0) != valid {
			t.Errorf("link_id %q: valid = %t, want %t (%v)", value, len(errs) == 0, valid, errs)
		}
	}

	for value, valid := range map[string]bool{"team-a": true, "": false} {
		_, errs := r.Schema["username"].ValidateFunc(value, "username")
		if (len(errs) == 0) != valid {
			t.Errorf("username %q: valid = %t, want %t (%v)", value, len(errs) == 0, valid, errs)
		}
	}
}
