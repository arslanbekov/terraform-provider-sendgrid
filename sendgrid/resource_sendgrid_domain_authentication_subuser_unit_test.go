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

const subuserDomainJSON = `{"id":123,"domain":"example.com","subdomain":"em","username":"team-a","valid":true}`

// fakeSubuserDomains serves the subuser domain endpoints for one subuser. It
// holds the IDs of the assigned domains in the order they were assigned and
// records the requests that change them.
type fakeSubuserDomains struct {
	held         []int
	changes      []string
	postBody     string
	failLookups  int   // answer this many single-domain GETs with 500 first
	limitLookups int   // answer this many single-domain GETs with 429 first
	deleteStatus int   // status of a DELETE, 204 when unset
	rejected     []int // domains SendGrid refuses to assign
	failList     bool  // answer the list of all domains with 500
	lookupLast   bool  // the single-domain GET returns the last domain, not the first
	postAdds     bool  // a POST adds the domain instead of replacing the ones held
	ignorePost   bool  // answer a POST with 201 and assign nothing
}

func fakeSubuserDomain(id int) string {
	return fmt.Sprintf(`{"id":%d,"domain":"d%d.example.com","subdomain":"em","username":"team-a","valid":true}`, id, id)
}

func (f *fakeSubuserDomains) mux(t *testing.T) *http.ServeMux {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /whitelabel/domains/subuser", func(w http.ResponseWriter, _ *http.Request) {
		switch {
		case f.limitLookups > 0:
			f.limitLookups--
			w.WriteHeader(http.StatusTooManyRequests)
		case f.failLookups > 0:
			f.failLookups--
			w.WriteHeader(http.StatusInternalServerError)
		case len(f.held) == 0:
			_, _ = w.Write([]byte(`{}`))
		case f.lookupLast:
			_, _ = w.Write([]byte(fakeSubuserDomain(f.held[len(f.held)-1])))
		default:
			_, _ = w.Write([]byte(fakeSubuserDomain(f.held[0])))
		}
	})
	mux.HandleFunc("GET /whitelabel/domains/subuser/all", func(w http.ResponseWriter, _ *http.Request) {
		if f.failList {
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		all := make([]string, 0, len(f.held))
		for _, id := range f.held {
			all = append(all, fakeSubuserDomain(id))
		}

		_, _ = w.Write([]byte("[" + strings.Join(all, ",") + "]"))
	})
	mux.HandleFunc("POST /whitelabel/domains/{id}/subuser", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.postBody = string(body)
		f.changes = append(f.changes, "POST "+r.PathValue("id"))

		var id int

		_, _ = fmt.Sscan(r.PathValue("id"), &id)

		if slices.Contains(f.rejected, id) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"message":"domain cannot be assigned"}]}`))

			return
		}

		if !f.ignorePost {
			if !f.postAdds {
				f.held = nil
			}

			if !slices.Contains(f.held, id) {
				f.held = append(f.held, id)
			}
		}

		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(fakeSubuserDomain(id)))
	})
	mux.HandleFunc("DELETE /whitelabel/domains/{id}/subuser", func(w http.ResponseWriter, r *http.Request) {
		f.changes = append(f.changes, "DELETE "+r.PathValue("id"))

		var id int

		_, _ = fmt.Sscan(r.PathValue("id"), &id)

		if f.deleteStatus != 0 {
			w.WriteHeader(f.deleteStatus)

			return
		}

		f.held = slices.DeleteFunc(f.held, func(held int) bool { return held == id })
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /whitelabel/domains/subuser", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the DELETE that is not scoped by domain ID must not be called")
		w.WriteHeader(http.StatusNoContent)
	})

	return mux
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

// Create ends with the wanted domain assigned whatever the subuser held before.
// It never takes another domain away itself, and it sends nothing when the
// wanted domain is assigned already.
func TestDomainAuthenticationSubuserCreate(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserDomains
		changes []string
		held    []int
	}{
		{"no domain assigned", fakeSubuserDomains{}, []string{"POST 123"}, []int{123}},
		{"another domain, SendGrid replaces it", fakeSubuserDomains{held: []int{999}}, []string{"POST 123"}, []int{123}},
		{
			"another domain, SendGrid keeps both",
			fakeSubuserDomains{held: []int{999}, postAdds: true},
			[]string{"POST 123"},
			[]int{999, 123},
		},
		{"wanted domain already assigned", fakeSubuserDomains{held: []int{123}}, nil, []int{123}},
		{"lookup fails", fakeSubuserDomains{failLookups: 1}, []string{"POST 123"}, []int{123}},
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

// Create must not leave a resource in state when SendGrid does not end up with
// the wanted domain assigned.
func TestDomainAuthenticationSubuserCreate_NotAssigned(t *testing.T) {
	tests := []struct {
		name string
		api  fakeSubuserDomains
	}{
		{"request accepted, nothing assigned", fakeSubuserDomains{ignorePost: true}},
		{"request accepted, another domain kept", fakeSubuserDomains{held: []int{999}, ignorePost: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, diags := createDomainAuthenticationSubuser(t, &tt.api)

			if !diags.HasError() {
				t.Fatal("Create() expected an error, got nil")
			}
			if d.Id() != "" {
				t.Errorf("Create() should not set ID on failure, got %q", d.Id())
			}
		})
	}
}

func TestDomainAuthenticationSubuserCreate_Error(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/domains/123/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errors":[{"message":"domain must be validated"}]}`))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	_ = d.Set("domain_id", "123")
	_ = d.Set("username", "team-a")

	diags := resourceSendgridDomainAuthenticationSubuserCreate(context.Background(), d, config)

	if !diags.HasError() {
		t.Fatal("Create() expected error for 400, got nil")
	}
	if d.Id() != "" {
		t.Errorf("Create() should not set ID on failure, got %q", d.Id())
	}
}

func TestDomainAuthenticationSubuserRead_Success(t *testing.T) {
	var username string
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/domains/subuser", func(w http.ResponseWriter, r *http.Request) {
		username = r.URL.Query().Get("username")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subuserDomainJSON))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	d.SetId("123/team-a")

	diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if username != "team-a" {
		t.Errorf("Read() queried username %q, want %q", username, "team-a")
	}
	if d.Get("domain_id") != "123" || d.Get("username") != "team-a" {
		t.Errorf("Read() domain_id=%v username=%v", d.Get("domain_id"), d.Get("username"))
	}
}

func TestDomainAuthenticationSubuserRead_ImportByUsername(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/domains/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subuserDomainJSON))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	d.SetId("team-a")

	diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Id() != "123/team-a" {
		t.Errorf("Read() should normalise ID, got %q", d.Id())
	}
	if d.Get("domain_id") != "123" || d.Get("username") != "team-a" {
		t.Errorf("Read() domain_id=%v username=%v", d.Get("domain_id"), d.Get("username"))
	}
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

// Changing domain_id assigns the new domain first and removes the previous one
// after that, so a domain SendGrid refuses does not cost the subuser the one it
// has. A replacement would remove the previous domain first.
func TestDomainAuthenticationSubuserUpdate(t *testing.T) {
	tests := []struct {
		name    string
		api     fakeSubuserDomains
		failed  bool
		changes []string
		held    []int
		id      string // ID left in state
	}{
		{
			"SendGrid replaces the domain",
			fakeSubuserDomains{held: []int{123}},
			false, []string{"POST 456", "DELETE 123"}, []int{456}, "456/team-a",
		},
		{
			"SendGrid keeps both domains",
			fakeSubuserDomains{held: []int{123}, postAdds: true},
			false, []string{"POST 456", "DELETE 123"}, []int{456}, "456/team-a",
		},
		{
			"new domain already assigned",
			fakeSubuserDomains{held: []int{456}},
			false, []string{"DELETE 123"}, []int{456}, "456/team-a",
		},
		{
			"new domain refused",
			fakeSubuserDomains{held: []int{123}, rejected: []int{456}},
			true, []string{"POST 456"}, []int{123}, "123/team-a",
		},
		{
			"request accepted, nothing assigned",
			fakeSubuserDomains{held: []int{123}, ignorePost: true},
			true, []string{"POST 456"}, []int{123}, "123/team-a",
		},
		{
			"new domain cannot be confirmed",
			fakeSubuserDomains{held: []int{123}, postAdds: true, failLookups: 2},
			true, []string{"POST 456"}, []int{123, 456}, "123/team-a",
		},
		{
			"previous domain cannot be removed",
			fakeSubuserDomains{held: []int{123}, postAdds: true, deleteStatus: http.StatusForbidden},
			true, []string{"POST 456", "DELETE 123"}, []int{123, 456}, "123/team-a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, config := setupMockServer(tt.api.mux(t))
			defer server.Close()

			d := existingDomainAuthenticationSubuser("123")
			_ = d.Set("domain_id", "456")

			diags := resourceSendgridDomainAuthenticationSubuserUpdate(context.Background(), d, config)

			if diags.HasError() != tt.failed {
				t.Fatalf("Update() error = %v, want failure: %t", diags, tt.failed)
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

// A rate-limited read is retried: failing it would fail an apply whose
// assignment went through.
func TestDomainAuthenticationSubuserRead_RateLimited(t *testing.T) {
	api := &fakeSubuserDomains{held: []int{123}, limitLookups: 1}
	d, diags := readDomainAuthenticationSubuser123(t, api)

	if len(diags) != 0 {
		t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
	}
	if d.Id() != "123/team-a" || d.Get("domain") != "d123.example.com" {
		t.Errorf("Read() ID = %q, domain = %v", d.Id(), d.Get("domain"))
	}
}

// readDomainAuthenticationSubuser123 runs Read for the resource that assigned
// domain 123 to subuser team-a.
func readDomainAuthenticationSubuser123(
	t *testing.T,
	api *fakeSubuserDomains,
) (*schema.ResourceData, diag.Diagnostics) {
	t.Helper()

	server, config := setupMockServer(api.mux(t))
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	d.SetId("123/team-a")
	_ = d.Set("domain_id", "123")
	_ = d.Set("username", "team-a")

	return d, resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)
}

// Terraform refreshes before it destroys. A subuser moved to another domain
// outside Terraform no longer has the association this resource manages, so
// Read must drop it from state: the destroy then has nothing to take away. The
// same goes for an import that names a domain the subuser does not hold.
func TestDomainAuthenticationSubuserRead_AnotherDomainAssigned(t *testing.T) {
	tests := []struct {
		name string
		api  fakeSubuserDomains
	}{
		{"moved to another domain", fakeSubuserDomains{held: []int{999}}},
		{"list of all domains cannot be read", fakeSubuserDomains{held: []int{999, 123}, failList: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held := slices.Clone(tt.api.held)
			d, diags := readDomainAuthenticationSubuser123(t, &tt.api)

			if diags.HasError() {
				t.Fatalf("Read() returned unexpected error: %v", diags)
			}
			if d.Id() != "" {
				t.Errorf("Read() should drop the resource from state, ID = %q", d.Id())
			}
			if len(diags) != 1 || diags[0].Severity != diag.Warning ||
				!strings.Contains(diags[0].Detail, "999") || !strings.Contains(diags[0].Detail, "123") {
				t.Errorf("Read() should warn which domain is assigned and which one it managed, got %+v", diags)
			}
			if len(tt.api.changes) != 0 || !slices.Equal(tt.api.held, held) {
				t.Errorf("Read() must change nothing, sent %v", tt.api.changes)
			}
		})
	}
}

// A subuser can hold several domains, and the lookup returns only one of them.
// The resource is still there as long as its own domain is among them.
func TestDomainAuthenticationSubuserRead_HeldAmongSeveral(t *testing.T) {
	api := &fakeSubuserDomains{held: []int{999, 123}}
	d, diags := readDomainAuthenticationSubuser123(t, api)

	if len(diags) != 0 {
		t.Fatalf("Read() returned unexpected diagnostics: %v", diags)
	}
	if d.Id() != "123/team-a" || d.Get("domain_id") != "123" || d.Get("domain") != "d123.example.com" {
		t.Errorf("Read() ID = %q, domain_id = %v, domain = %v", d.Id(), d.Get("domain_id"), d.Get("domain"))
	}
}

func TestDomainAuthenticationSubuserRead_NotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/domains/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	d.SetId("123/team-a")

	diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() should not return error for 404, got: %v", diags)
	}
	if d.Id() != "" {
		t.Errorf("Read() should clear ID on 404, got: %s", d.Id())
	}
}

func TestDomainAuthenticationSubuserRead_NoAssociation(t *testing.T) {
	for _, body := range []string{`{}`, ``} {
		t.Run(body, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/whitelabel/domains/subuser", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(body))
			})

			server, config := setupMockServer(mux)
			defer server.Close()

			d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
			d.SetId("123/team-a")

			diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

			if diags.HasError() {
				t.Fatalf("Read() returned unexpected error: %v", diags)
			}
			if d.Id() != "" {
				t.Errorf("Read() should clear ID when no domain is assigned, got: %s", d.Id())
			}
		})
	}
}

func TestDomainAuthenticationSubuserRead_ServerError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/domains/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	d.SetId("123/team-a")

	diags := resourceSendgridDomainAuthenticationSubuserRead(context.Background(), d, config)

	if !diags.HasError() {
		t.Fatal("Read() expected error for 500, got nil")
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
		})
	}
}

func TestDomainAuthenticationSubuserDelete_Error(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/domains/123/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridDomainAuthenticationSubuser().TestResourceData()
	d.SetId("123/team-a")
	_ = d.Set("domain_id", "123")
	_ = d.Set("username", "team-a")

	diags := resourceSendgridDomainAuthenticationSubuserDelete(context.Background(), d, config)

	if !diags.HasError() {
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
