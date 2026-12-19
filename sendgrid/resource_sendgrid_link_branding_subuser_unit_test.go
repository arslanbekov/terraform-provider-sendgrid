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
)

const subuserLinkJSON = `{"id":456,"domain":"example.com","subdomain":"click","username":"team-a","valid":true}`

// fakeSubuserLinks serves the subuser link endpoints for one subuser. It holds
// the ID of the assigned link, 0 for none, and records the requests that change it.
type fakeSubuserLinks struct {
	assigned     int
	changes      []string
	postBody     string
	failLookups  int  // answer this many GETs with 500 first
	limitLookups int  // answer this many GETs with 429 first
	deleteStatus int  // status of a DELETE, 204 when unset
	ignorePost   bool // answer a POST with 200 and assign nothing
}

func (f *fakeSubuserLinks) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /whitelabel/links/subuser", func(w http.ResponseWriter, _ *http.Request) {
		if f.limitLookups > 0 {
			f.limitLookups--
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}

		if f.failLookups > 0 {
			f.failLookups--
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		f.writeAssigned(w)
	})
	mux.HandleFunc("DELETE /whitelabel/links/subuser", func(w http.ResponseWriter, _ *http.Request) {
		f.changes = append(f.changes, "DELETE")

		if f.deleteStatus != 0 {
			w.WriteHeader(f.deleteStatus)

			return
		}

		f.assigned = 0
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /whitelabel/links/{id}/subuser", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.postBody = string(body)
		f.changes = append(f.changes, "POST "+r.PathValue("id"))

		if !f.ignorePost {
			_, _ = fmt.Sscan(r.PathValue("id"), &f.assigned)
		}

		f.writeAssigned(w)
	})

	return mux
}

func (f *fakeSubuserLinks) writeAssigned(w http.ResponseWriter) {
	if f.assigned == 0 {
		_, _ = w.Write([]byte(`{}`))

		return
	}

	_, _ = fmt.Fprintf(w,
		`{"id":%d,"domain":"example.com","subdomain":"click","username":"team-a","valid":true}`, f.assigned)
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
		{"lookup fails", fakeSubuserLinks{failLookups: 1}, []string{"POST 456"}},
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
			if d.Id() != "456/team-a" || d.Get("link_id") != "456" {
				t.Errorf("Create() ID = %q, link_id = %v", d.Id(), d.Get("link_id"))
			}
			if d.Get("domain") != "example.com" || d.Get("subdomain") != "click" || d.Get("valid") != true {
				t.Errorf("Create() unexpected computed attrs: %v %v %v", d.Get("domain"), d.Get("subdomain"), d.Get("valid"))
			}
		})
	}
}

// Create must not leave a resource in state when SendGrid does not end up with
// the wanted link assigned.
func TestLinkBrandingSubuserCreate_NotAssigned(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserLinks
		changes []string
	}{
		{"request accepted, nothing assigned", fakeSubuserLinks{ignorePost: true}, []string{"POST 456"}},
		{
			"request accepted, another link kept",
			fakeSubuserLinks{assigned: 999, failLookups: 1, ignorePost: true},
			[]string{"POST 456"},
		},
		{
			"other link cannot be taken away",
			fakeSubuserLinks{assigned: 999, deleteStatus: http.StatusForbidden},
			[]string{"DELETE"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, diags := createLinkBrandingSubuser(t, &tt.api)

			if !diags.HasError() {
				t.Fatal("Create() expected an error, got nil")
			}
			if !slices.Equal(tt.api.changes, tt.changes) {
				t.Errorf("Create() sent %v, want %v", tt.api.changes, tt.changes)
			}
			if d.Id() != "" {
				t.Errorf("Create() should not set ID on failure, got %q", d.Id())
			}
		})
	}
}

func TestLinkBrandingSubuserCreate_Error(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/456/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errors":[{"message":"link must be validated"}]}`))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	_ = d.Set("link_id", "456")
	_ = d.Set("username", "team-a")

	diags := resourceSendgridLinkBrandingSubuserCreate(context.Background(), d, config)

	if !diags.HasError() {
		t.Fatal("Create() expected error for 400, got nil")
	}
	if d.Id() != "" {
		t.Errorf("Create() should not set ID on failure, got %q", d.Id())
	}
}

func TestLinkBrandingSubuserRead_Success(t *testing.T) {
	var username string
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		username = r.URL.Query().Get("username")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subuserLinkJSON))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("456/team-a")

	diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if username != "team-a" {
		t.Errorf("Read() queried username %q, want %q", username, "team-a")
	}
	if d.Get("link_id") != "456" || d.Get("username") != "team-a" {
		t.Errorf("Read() link_id=%v username=%v", d.Get("link_id"), d.Get("username"))
	}
}

func TestLinkBrandingSubuserRead_ImportByUsername(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subuserLinkJSON))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("team-a")

	diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Id() != "456/team-a" {
		t.Errorf("Read() should normalise ID, got %q", d.Id())
	}
	if d.Get("link_id") != "456" || d.Get("username") != "team-a" {
		t.Errorf("Read() link_id=%v username=%v", d.Get("link_id"), d.Get("username"))
	}
}

// Terraform refreshes before it destroys. A subuser given another link outside
// Terraform no longer has the association this resource manages, so Read must
// drop it from state: the destroy then has nothing to take away. The same goes
// for an import that names a link the subuser does not have.
func TestLinkBrandingSubuserRead_AnotherLinkAssigned(t *testing.T) {
	api := &fakeSubuserLinks{assigned: 999}
	server, config := setupMockServer(api.mux())
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("456/team-a")
	_ = d.Set("link_id", "456")
	_ = d.Set("username", "team-a")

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

			d := resourceSendgridLinkBrandingSubuser().TestResourceData()
			d.SetId("456/team-a")

			diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

			if diags.HasError() {
				t.Fatalf("Read() returned unexpected error: %v", diags)
			}
			if d.Id() != "" {
				t.Errorf("Read() should clear ID, got: %s", d.Id())
			}
		})
	}
}

func TestLinkBrandingSubuserRead_ServerError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("456/team-a")

	diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

	if !diags.HasError() {
		t.Fatal("Read() expected error for 500, got nil")
	}
}

// deleteLinkBrandingSubuser runs Delete for link 456 and subuser team-a against a
// server whose GET answers with assigned (status getStatus) and whose DELETE
// answers with deleteStatus. It reports whether the DELETE was sent.
func deleteLinkBrandingSubuser(
	t *testing.T,
	getStatus int,
	assigned string,
	deleteStatus int,
) (bool, bool) {
	t.Helper()

	deleted := false
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("username"); got != "team-a" {
			t.Errorf("%s queried username %q, want %q", r.Method, got, "team-a")
		}

		if r.Method == http.MethodDelete {
			deleted = true
			w.WriteHeader(deleteStatus)

			return
		}

		w.WriteHeader(getStatus)
		_, _ = w.Write([]byte(assigned))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("456/team-a")
	_ = d.Set("link_id", "456")
	_ = d.Set("username", "team-a")

	diags := resourceSendgridLinkBrandingSubuserDelete(context.Background(), d, config)

	return deleted, diags.HasError()
}

func TestLinkBrandingSubuserDelete(t *testing.T) {
	deleted, failed := deleteLinkBrandingSubuser(t, http.StatusOK, subuserLinkJSON, http.StatusNoContent)

	if failed {
		t.Fatal("Delete() returned unexpected error")
	}
	if !deleted {
		t.Error("Delete() should disassociate the link held in state")
	}
}

// SendGrid disassociates by username alone. A subuser that was given another
// link since the last refresh must keep it.
func TestLinkBrandingSubuserDelete_KeepsAnotherLink(t *testing.T) {
	deleted, failed := deleteLinkBrandingSubuser(t,
		http.StatusOK, `{"id":999,"domain":"other.example.com"}`, http.StatusNoContent)

	if failed {
		t.Fatal("Delete() returned unexpected error")
	}
	if deleted {
		t.Error("Delete() must not disassociate a link this resource does not own")
	}
}

// A rate-limited lookup before the removal is retried, not taken for a failure
// or for a subuser without a link.
func TestLinkBrandingSubuserDelete_RateLimitedLookup(t *testing.T) {
	api := &fakeSubuserLinks{assigned: 456, limitLookups: 1}
	server, config := setupMockServer(api.mux())
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("456/team-a")
	_ = d.Set("link_id", "456")
	_ = d.Set("username", "team-a")

	diags := resourceSendgridLinkBrandingSubuserDelete(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Delete() returned unexpected error: %v", diags)
	}
	if !slices.Equal(api.changes, []string{"DELETE"}) || api.assigned != 0 {
		t.Errorf("Delete() sent %v, want the link disassociated", api.changes)
	}
}

func TestLinkBrandingSubuserDelete_AlreadyGone(t *testing.T) {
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
			deleted, failed := deleteLinkBrandingSubuser(t, tt.status, tt.body, http.StatusNoContent)

			if failed {
				t.Fatal("Delete() returned unexpected error")
			}
			if deleted {
				t.Error("Delete() has nothing to disassociate")
			}
		})
	}
}

func TestLinkBrandingSubuserDelete_Errors(t *testing.T) {
	tests := []struct {
		name         string
		getStatus    int
		deleteStatus int
	}{
		{"read fails", http.StatusInternalServerError, http.StatusNoContent},
		{"disassociation fails", http.StatusOK, http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, failed := deleteLinkBrandingSubuser(t, tt.getStatus, subuserLinkJSON, tt.deleteStatus)

			if !failed {
				t.Fatal("Delete() expected an error, got nil")
			}
		})
	}
}

func TestLinkBrandingSubuserResourceSchema(t *testing.T) {
	r := resourceSendgridLinkBrandingSubuser()

	for _, field := range []string{"link_id", "username"} {
		s := r.Schema[field]
		if s == nil || !s.Required || !s.ForceNew {
			t.Errorf("%s should be Required and ForceNew: %+v", field, s)
		}
	}

	for _, field := range []string{"domain", "subdomain", "valid"} {
		s := r.Schema[field]
		if s == nil || !s.Computed {
			t.Errorf("%s should be Computed: %+v", field, s)
		}
	}

	if r.UpdateContext != nil {
		t.Error("resource must not have an update, both arguments force replacement")
	}
	if r.Importer == nil {
		t.Error("resource should support import")
	}

	if Provider().ResourcesMap["sendgrid_link_branding_subuser"] == nil {
		t.Error("sendgrid_link_branding_subuser is not registered in the provider")
	}
}
