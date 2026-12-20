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

// fakeSubuserDomains serves the subuser domain endpoints for one subuser. It
// holds the IDs of the assigned domains in the order they were assigned and
// records the requests that change them or try to.
type fakeSubuserDomains struct {
	held     []int
	unlisted []int // held, but left out of the list of all domains
	changes  []string
	postBody string
	username string // the username of the last request

	failLists    int    // answer this many list GETs with 500 first
	limitLists   int    // answer this many list GETs with 429 first
	listStatus   int    // status of every list GET, 200 when unset
	failLookups  int    // answer this many single-domain GETs with 500 first
	deleteStatus int    // status of a DELETE, 204 when unset
	rejected     []int  // domains SendGrid refuses to add
	ignoreAdd    bool   // answer a request to add with 201 and assign nothing
	onAdd        func() // runs after a request to add
}

func fakeSubuserDomain(id int) string {
	return fmt.Sprintf(`{"id":%d,"domain":"d%d.example.com","subdomain":"em","username":"team-a","valid":true}`, id, id)
}

func (f *fakeSubuserDomains) mux(t *testing.T) *http.ServeMux {
	t.Helper()

	domainID := func(r *http.Request) int {
		var id int

		_, _ = fmt.Sscan(r.PathValue("id"), &id)

		return id
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /whitelabel/domains/subuser/all", func(w http.ResponseWriter, r *http.Request) {
		f.username = r.URL.Query().Get("username")

		switch {
		case f.limitLists > 0:
			f.limitLists--
			w.WriteHeader(http.StatusTooManyRequests)
		case f.failLists > 0:
			f.failLists--
			w.WriteHeader(http.StatusInternalServerError)
		case f.listStatus != 0:
			w.WriteHeader(f.listStatus)
			_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
		default:
			all := make([]string, 0, len(f.held))

			for _, id := range f.held {
				if !slices.Contains(f.unlisted, id) {
					all = append(all, fakeSubuserDomain(id))
				}
			}

			_, _ = w.Write([]byte("[" + strings.Join(all, ",") + "]"))
		}
	})
	mux.HandleFunc("GET /whitelabel/domains/subuser", func(w http.ResponseWriter, r *http.Request) {
		f.username = r.URL.Query().Get("username")

		switch {
		case f.failLookups > 0:
			f.failLookups--
			w.WriteHeader(http.StatusInternalServerError)
		case len(f.held) == 0:
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(fakeSubuserDomain(f.held[0])))
		}
	})
	mux.HandleFunc("POST /whitelabel/domains/{id}/subuser:add", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.postBody = string(body)
		f.changes = append(f.changes, "ADD "+r.PathValue("id"))

		id := domainID(r)

		switch {
		case slices.Contains(f.rejected, id):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"message":"domain cannot be assigned"}]}`))
		default:
			if !f.ignoreAdd && !slices.Contains(f.held, id) {
				f.held = append(f.held, id)
			}

			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(fakeSubuserDomain(id)))
		}

		if f.onAdd != nil {
			f.onAdd()
		}
	})
	mux.HandleFunc("POST /whitelabel/domains/{id}/subuser", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the single-domain assignment must not be used: SendGrid may replace the subuser's other domains")
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("DELETE /whitelabel/domains/{id}/subuser", func(w http.ResponseWriter, r *http.Request) {
		f.username = r.URL.Query().Get("username")
		f.changes = append(f.changes, "DELETE "+r.PathValue("id"))

		if f.deleteStatus != 0 {
			w.WriteHeader(f.deleteStatus)

			return
		}

		id := domainID(r)
		f.held = slices.DeleteFunc(f.held, func(held int) bool { return held == id })
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /whitelabel/domains/subuser", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the DELETE that is not scoped by domain ID must not be called")
		w.WriteHeader(http.StatusNoContent)
	})

	return mux
}

// existingDomainAuthenticationSubuser is the resource as Terraform holds it in
// state for subuser team-a with the given domain.
func existingDomainAuthenticationSubuser(domainID string) *schema.ResourceData {
	return resourceSendgridDomainAuthenticationSubuser().Data(&terraform.InstanceState{
		ID: domainID + "/team-a",
		Attributes: map[string]string{
			"id": domainID + "/team-a", "domain_id": domainID, "username": "team-a",
		},
	})
}

// createDomainAuthenticationSubuser runs Create for domain 123 and subuser team-a.
func createDomainAuthenticationSubuser(
	t *testing.T,
	api *fakeSubuserDomains,
) (*schema.ResourceData, diag.Diagnostics) {
	t.Helper()

	server, config := setupMockServer(api.mux(t))
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	_ = d.Set("domain_id", "123")
	_ = d.Set("username", "team-a")

	return d, resourceSendgridDomainAuthenticationSubuserCreate(context.Background(), d, config)
}

// Create adds the domain to the ones the subuser holds, takes none of them
// away, and sends nothing when the subuser holds the domain already.
func TestDomainAuthenticationSubuserCreate(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserDomains
		changes []string
		held    []int
	}{
		{"no domain assigned", fakeSubuserDomains{}, []string{"ADD 123"}, []int{123}},
		{"another domain is kept", fakeSubuserDomains{held: []int{999}}, []string{"ADD 123"}, []int{999, 123}},
		{"domain already assigned", fakeSubuserDomains{held: []int{123}}, nil, []int{123}},
		{"domain already assigned among several", fakeSubuserDomains{held: []int{999, 123}}, nil, []int{999, 123}},
		{
			// An assignment made through the single-domain request, should
			// SendGrid keep it out of the list.
			"domain already assigned, not in the list",
			fakeSubuserDomains{held: []int{123}, unlisted: []int{123}},
			nil, []int{123},
		},
		{"list is rate limited", fakeSubuserDomains{limitLists: 1}, []string{"ADD 123"}, []int{123}},
		{
			// The lookup only spares a request for a domain the list does not
			// show: the request adds a domain and takes none away.
			"lookup cannot be read",
			fakeSubuserDomains{held: []int{999}, failLookups: 1},
			[]string{"ADD 123"}, []int{999, 123},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, diags := createDomainAuthenticationSubuser(t, &tt.api)

			if diags.HasError() {
				t.Fatalf("Create() returned unexpected error: %v", diags)
			}
			if !slices.Equal(tt.api.changes, tt.changes) || !slices.Equal(tt.api.held, tt.held) {
				t.Errorf("Create() sent %v and left %v, want %v and %v", tt.api.changes, tt.api.held, tt.changes, tt.held)
			}
			if len(tt.changes) > 0 && tt.api.postBody != `{"username":"team-a"}` {
				t.Errorf("Create() body = %s", tt.api.postBody)
			}
			if d.Id() != "123/team-a" || d.Get("domain_id") != "123" {
				t.Errorf("Create() ID = %q, domain_id = %v", d.Id(), d.Get("domain_id"))
			}
			if d.Get("domain") != "d123.example.com" || d.Get("subdomain") != "em" || d.Get("valid") != true {
				t.Errorf("Create() unexpected computed attrs: %v %v %v", d.Get("domain"), d.Get("subdomain"), d.Get("valid"))
			}
		})
	}
}

// A failed Create leaves no resource in state and sends nothing while it cannot
// tell what the subuser holds.
func TestDomainAuthenticationSubuserCreate_Failures(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserDomains
		changes []string
		message string
	}{
		{"list cannot be read", fakeSubuserDomains{held: []int{999}, failLists: 1}, nil, "500"},
		{"request refused", fakeSubuserDomains{rejected: []int{123}}, []string{"ADD 123"}, "cannot be assigned"},
		{"request accepted, nothing assigned", fakeSubuserDomains{ignoreAdd: true}, []string{"ADD 123"}, "does not report"},
		{
			"no room for another domain",
			fakeSubuserDomains{held: []int{1, 2, 3, 4, 5}, rejected: []int{123}},
			[]string{"ADD 123"}, "already has 5 authenticated domains",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held := slices.Clone(tt.api.held)
			d, diags := createDomainAuthenticationSubuser(t, &tt.api)

			if !diags.HasError() {
				t.Fatal("Create() expected an error, got nil")
			}
			if !strings.Contains(diags[0].Summary+diags[0].Detail, tt.message) {
				t.Errorf("Create() error = %q, want it to mention %q", diags[0].Summary, tt.message)
			}
			if !slices.Equal(tt.api.changes, tt.changes) || !slices.Equal(tt.api.held, held) {
				t.Errorf("Create() sent %v and left %v, want %v and %v", tt.api.changes, tt.api.held, tt.changes, held)
			}
			if d.Id() != "" {
				t.Errorf("Create() should not set ID on failure, got %q", d.Id())
			}
		})
	}
}

// Changing domain_id adds the new domain first and removes the previous one
// after that, so a domain SendGrid refuses does not cost the subuser the one it
// has. A replacement would remove the previous domain first.
func TestDomainAuthenticationSubuserUpdate(t *testing.T) {
	listFailsAfterAdd := func(api *fakeSubuserDomains) { api.onAdd = func() { api.failLists = 1 } }

	tests := []struct {
		name    string
		api     fakeSubuserDomains
		setup   func(*fakeSubuserDomains)
		failed  bool
		changes []string
		held    []int
		id      string // ID left in state
		message string
	}{
		{
			"new domain added, previous one removed",
			fakeSubuserDomains{held: []int{123}}, nil,
			false, []string{"ADD 456", "DELETE 123"}, []int{456}, "456/team-a", "",
		},
		{
			"the subuser's other domains are kept",
			fakeSubuserDomains{held: []int{999, 123}}, nil,
			false, []string{"ADD 456", "DELETE 123"}, []int{999, 456}, "456/team-a", "",
		},
		{
			// As after a change that added the new domain and then failed to remove the previous one.
			"new domain already assigned",
			fakeSubuserDomains{held: []int{123, 456}}, nil,
			false, []string{"DELETE 123"}, []int{456}, "456/team-a", "",
		},
		{
			"new domain refused",
			fakeSubuserDomains{held: []int{123}, rejected: []int{456}}, nil,
			true, []string{"ADD 456"}, []int{123}, "123/team-a", "cannot be assigned",
		},
		{
			"request accepted, nothing assigned",
			fakeSubuserDomains{held: []int{123}, ignoreAdd: true}, nil,
			true, []string{"ADD 456"}, []int{123}, "123/team-a", "does not report",
		},
		{
			"new domain cannot be confirmed",
			fakeSubuserDomains{held: []int{123}}, listFailsAfterAdd,
			true, []string{"ADD 456"}, []int{123, 456}, "123/team-a", "",
		},
		{
			"previous domain cannot be removed",
			fakeSubuserDomains{held: []int{123}, deleteStatus: http.StatusForbidden}, nil,
			true, []string{"ADD 456", "DELETE 123"}, []int{123, 456}, "123/team-a", "",
		},
		{
			// The previous domain is not removed to make room: that would bring
			// back the loss this order of steps avoids.
			"no room for the new domain",
			fakeSubuserDomains{held: []int{1, 2, 3, 4, 123}, rejected: []int{456}}, nil,
			true, []string{"ADD 456"}, []int{1, 2, 3, 4, 123}, "123/team-a", "already has 5 authenticated domains",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(&tt.api)
			}

			server, config := setupMockServer(tt.api.mux(t))
			defer server.Close()

			d := existingDomainAuthenticationSubuser("123")
			_ = d.Set("domain_id", "456")

			diags := resourceSendgridDomainAuthenticationSubuserUpdate(context.Background(), d, config)

			if diags.HasError() != tt.failed {
				t.Fatalf("Update() error = %v, want failure: %t", diags, tt.failed)
			}
			if tt.failed && !strings.Contains(diags[0].Summary+diags[0].Detail, tt.message) {
				t.Errorf("Update() error = %q, want it to mention %q", diags[0].Summary, tt.message)
			}
			if !slices.Equal(tt.api.changes, tt.changes) || !slices.Equal(tt.api.held, tt.held) {
				t.Errorf("Update() sent %v and left %v, want %v and %v", tt.api.changes, tt.api.held, tt.changes, tt.held)
			}

			domainID, _, _ := strings.Cut(tt.id, "/")
			if state := d.State(); state == nil || state.ID != tt.id || state.Attributes["domain_id"] != domainID {
				t.Errorf("Update() left state %+v, want ID %s", state, tt.id)
			}
		})
	}
}

// The resource exists for as long as the subuser holds its domain, whatever
// other domains the subuser has.
func TestDomainAuthenticationSubuserRead(t *testing.T) {
	tests := []struct {
		name string
		api  fakeSubuserDomains
	}{
		{"only domain", fakeSubuserDomains{held: []int{123}}},
		{"one of several", fakeSubuserDomains{held: []int{999, 123, 555}}},
		{"list is rate limited", fakeSubuserDomains{held: []int{123}, limitLists: 1}},
		{"not in the list, returned by the lookup", fakeSubuserDomains{held: []int{123}, unlisted: []int{123}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux(t))
			defer server.Close()

			d := existingDomainAuthenticationSubuser("123")
			diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

			if len(diags) != 0 {
				t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
			}
			if tt.api.username != "team-a" {
				t.Errorf("Read() queried username %q, want %q", tt.api.username, "team-a")
			}
			if d.Id() != "123/team-a" || d.Get("domain_id") != "123" || d.Get("username") != "team-a" ||
				d.Get("domain") != "d123.example.com" || d.Get("valid") != true {
				t.Errorf("Read() ID=%q domain_id=%v username=%v domain=%v valid=%v",
					d.Id(), d.Get("domain_id"), d.Get("username"), d.Get("domain"), d.Get("valid"))
			}
		})
	}
}

// State written by an earlier provider version can hold another domain in
// domain_id: that version recorded the domain it found assigned. The ID still
// names the resource's own domain, and a refresh puts it back.
func TestDomainAuthenticationSubuserRead_RepairsDomainID(t *testing.T) {
	api := &fakeSubuserDomains{held: []int{999, 123}}
	server, config := setupMockServer(api.mux(t))
	defer server.Close()

	d := existingDomainAuthenticationSubuser("123")
	_ = d.Set("domain_id", "999")

	if diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config); len(diags) != 0 {
		t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
	}
	if d.Id() != "123/team-a" || d.Get("domain_id") != "123" || d.Get("domain") != "d123.example.com" {
		t.Errorf("Read() ID=%q domain_id=%v domain=%v", d.Id(), d.Get("domain_id"), d.Get("domain"))
	}
}

// The resource leaves state once SendGrid was read successfully and the subuser
// does not hold the domain. Terraform refreshes before it destroys, so a
// destroy then has nothing to remove, least of all another domain.
func TestDomainAuthenticationSubuserRead_Gone(t *testing.T) {
	tests := []struct {
		name string
		api  fakeSubuserDomains
	}{
		{"no domain assigned", fakeSubuserDomains{}},
		{"only another domain assigned", fakeSubuserDomains{held: []int{999}}},
		{"list answers 404", fakeSubuserDomains{listStatus: http.StatusNotFound}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held := slices.Clone(tt.api.held)
			server, config := setupMockServer(tt.api.mux(t))
			defer server.Close()

			d := existingDomainAuthenticationSubuser("123")
			diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

			if len(diags) != 0 {
				t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
			}
			if d.Id() != "" {
				t.Errorf("Read() should drop the resource from state, ID = %q", d.Id())
			}
			if len(tt.api.changes) != 0 || !slices.Equal(tt.api.held, held) {
				t.Errorf("Read() must change nothing, sent %v", tt.api.changes)
			}
		})
	}
}

// A request that fails says nothing about the domain. The resource must stay in
// state: dropping it would leave a real assignment unmanaged after a destroy.
func TestDomainAuthenticationSubuserRead_Unknown(t *testing.T) {
	tests := []struct {
		name string
		api  fakeSubuserDomains
	}{
		{"list cannot be read", fakeSubuserDomains{held: []int{999, 123}, failLists: 1}},
		{"lookup cannot be read", fakeSubuserDomains{held: []int{999}, failLookups: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux(t))
			defer server.Close()

			d := existingDomainAuthenticationSubuser("123")
			diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

			if !diags.HasError() {
				t.Fatal("Read() expected an error, got nil")
			}
			if d.Id() != "123/team-a" {
				t.Errorf("Read() must keep the resource when the assignment is unknown, ID = %q", d.Id())
			}
		})
	}
}

// An import by "domainID/username" names the domain to manage. A bare username
// works only for a subuser with exactly one domain: picking one of several
// would put a domain nobody chose under a resource that can remove it.
func TestDomainAuthenticationSubuserImport(t *testing.T) {
	tests := []struct {
		name     string
		importID string
		api      fakeSubuserDomains
		id       string // ID after import and read, "" when nothing is imported
		message  string // the import fails with this
	}{
		{"domain and username", "123/team-a", fakeSubuserDomains{held: []int{999, 123}}, "123/team-a", ""},
		{"username, one domain", "team-a", fakeSubuserDomains{held: []int{123}}, "123/team-a", ""},
		{
			"username, one domain that is not in the list",
			"team-a", fakeSubuserDomains{held: []int{123}, unlisted: []int{123}}, "123/team-a", "",
		},
		{"username, no domain", "team-a", fakeSubuserDomains{}, "", "no authenticated domain is assigned"},
		{
			"username, several domains",
			"team-a", fakeSubuserDomains{held: []int{123, 456, 789}}, "", "123/team-a, 456/team-a, 789/team-a",
		},
		{"username, list cannot be read", "team-a", fakeSubuserDomains{held: []int{123}, failLists: 1}, "", "500"},
		{"a domain the subuser does not hold", "555/team-a", fakeSubuserDomains{held: []int{123}}, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux(t))
			defer server.Close()

			d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
			d.SetId(tt.importID)

			imported, err := resourceSendgridDomainAuthenticationSubuserImport(context.Background(), d, config)

			if tt.message != "" {
				if err == nil || !strings.Contains(err.Error(), tt.message) {
					t.Fatalf("Import() error = %v, want it to mention %q", err, tt.message)
				}

				return
			}

			if err != nil || len(imported) != 1 {
				t.Fatalf("Import() = %v, %v", imported, err)
			}

			diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), imported[0], config)

			if diags.HasError() {
				t.Fatalf("Read() returned unexpected error: %v", diags)
			}
			if d.Id() != tt.id {
				t.Errorf("import left ID %q, want %q", d.Id(), tt.id)
			}
			if tt.id != "" && (d.Get("domain_id") != "123" || d.Get("username") != "team-a") {
				t.Errorf("import left domain_id=%v username=%v", d.Get("domain_id"), d.Get("username"))
			}
			if len(tt.api.changes) != 0 {
				t.Errorf("import must change nothing, sent %v", tt.api.changes)
			}
		})
	}
}

// Delete removes the domain this resource assigned and no other. State written
// by an earlier provider version can hold another domain in domain_id, the one
// found assigned at the last refresh: the ID still names the resource's own.
func TestDomainAuthenticationSubuserDelete(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		domainID string
		held     []int
		changes  []string
		left     []int
	}{
		{"own domain", "123/team-a", "123", []int{123}, []string{"DELETE 123"}, nil},
		{"own domain among several", "123/team-a", "123", []int{999, 123}, []string{"DELETE 123"}, []int{999}},
		{"another domain in domain_id", "123/team-a", "999", []int{999}, []string{"DELETE 123"}, []int{999}},
		{"ID without a domain", "team-a", "123", []int{123}, []string{"DELETE 123"}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeSubuserDomains{held: tt.held}
			server, config := setupMockServer(api.mux(t))
			defer server.Close()

			d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
			d.SetId(tt.id)
			_ = d.Set("domain_id", tt.domainID)
			_ = d.Set("username", "team-a")

			diags := resourceSendgridDomainAuthenticationSubuserDelete(context.Background(), d, config)

			if diags.HasError() {
				t.Fatalf("Delete() returned unexpected error: %v", diags)
			}
			if !slices.Equal(api.changes, tt.changes) || !slices.Equal(api.held, tt.left) {
				t.Errorf("Delete() sent %v and left %v, want %v and %v", api.changes, api.held, tt.changes, tt.left)
			}
			if api.username != "team-a" {
				t.Errorf("Delete() sent username %q, want %q", api.username, "team-a")
			}
		})
	}
}

func TestDomainAuthenticationSubuserDelete_Error(t *testing.T) {
	api := &fakeSubuserDomains{held: []int{123}, deleteStatus: http.StatusForbidden}
	server, config := setupMockServer(api.mux(t))
	defer server.Close()

	d := existingDomainAuthenticationSubuser("123")

	if diags := resourceSendgridDomainAuthenticationSubuserDelete(context.Background(), d, config); !diags.HasError() {
		t.Fatal("Delete() expected error for 403, got nil")
	}
}

func TestDomainAuthenticationSubuserResourceSchema(t *testing.T) {
	r := resourceSendgridDomainAuthenticationSubuser()

	if s := r.Schema["domain_id"]; s == nil || !s.Required || s.ForceNew {
		t.Errorf("domain_id should be Required and change in place: %+v", s)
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
		t.Error("resource should update domain_id in place")
	}
	if r.Importer == nil {
		t.Error("resource should support import")
	}
}

// IDs are compared as strings, so only the form SendGrid itself returns may pass.
func TestDomainAuthenticationSubuserResourceSchema_Validation(t *testing.T) {
	r := resourceSendgridDomainAuthenticationSubuser()

	for value, valid := range map[string]bool{
		"123": true, "9": true, "000123": false, "0": false, "-123": false, "invalid": false, "": false,
	} {
		_, errs := r.Schema["domain_id"].ValidateFunc(value, "domain_id")
		if (len(errs) == 0) != valid {
			t.Errorf("domain_id %q: valid = %t, want %t (%v)", value, len(errs) == 0, valid, errs)
		}
	}

	for value, valid := range map[string]bool{"team-a": true, "": false} {
		_, errs := r.Schema["username"].ValidateFunc(value, "username")
		if (len(errs) == 0) != valid {
			t.Errorf("username %q: valid = %t, want %t (%v)", value, len(errs) == 0, valid, errs)
		}
	}
}
