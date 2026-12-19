package sendgrid

import (
	"context"
	"io"
	"net/http"
	"testing"
)

const subuserLinkJSON = `{"id":456,"domain":"example.com","subdomain":"click","username":"team-a","valid":true}`

func TestLinkBrandingSubuserCreate_Success(t *testing.T) {
	var postBody string
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/456/subuser", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		body, _ := io.ReadAll(r.Body)
		postBody = string(body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subuserLinkJSON))
	})
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subuserLinkJSON))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	_ = d.Set("link_id", "456")
	_ = d.Set("username", "team-a")

	diags := resourceSendgridLinkBrandingSubuserCreate(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Create() returned unexpected error: %v", diags)
	}
	if postBody != `{"username":"team-a"}` {
		t.Errorf("Create() body = %s", postBody)
	}
	if d.Id() != "456/team-a" {
		t.Errorf("Create() ID = %q, want %q", d.Id(), "456/team-a")
	}
	if d.Get("domain") != "example.com" || d.Get("subdomain") != "click" || d.Get("valid") != true {
		t.Errorf("Create() unexpected computed attrs: %v %v %v", d.Get("domain"), d.Get("subdomain"), d.Get("valid"))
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

func TestLinkBrandingSubuserRead_Drift(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":999,"domain":"other.example.com","subdomain":"click"}`))
	})

	server, config := setupMockServer(mux)
	defer server.Close()

	d := resourceSendgridLinkBrandingSubuser().TestResourceData()
	d.SetId("456/team-a")
	_ = d.Set("link_id", "456")

	diags := resourceSendgridLinkBrandingSubuserRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Get("link_id") != "999" {
		t.Errorf("Read() should report the actual link_id, got %v", d.Get("link_id"))
	}
	if d.Id() != "456/team-a" {
		t.Errorf("Read() should keep ID, got %q", d.Id())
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
// link outside Terraform must keep it.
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

func TestLinkBrandingSubuserDelete_AlreadyGone(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"not found", http.StatusNotFound, `{"errors":[{"message":"not found"}]}`},
		{"no link assigned", http.StatusOK, `{}`},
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
