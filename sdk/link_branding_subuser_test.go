package sendgrid_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
)

func TestClient_AssociateLinkBrandingSubuser(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/links/456/subuser", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"username":"team-a"}` {
			t.Errorf("unexpected body: %s", body)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":456,"domain":"example.com","subdomain":"click","username":"team-a","valid":true}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	link, reqErr := client.AssociateLinkBrandingSubuser(context.Background(), "456", "team-a")

	if reqErr.Err != nil {
		t.Fatalf("unexpected error: %v", reqErr.Err)
	}
	if link.ID != 456 || link.Domain != "example.com" {
		t.Errorf("unexpected link: %+v", link)
	}
}

func TestClient_AssociateLinkBrandingSubuser_Error(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/links/456/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errors":[{"message":"link not validated"}]}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	_, reqErr := client.AssociateLinkBrandingSubuser(context.Background(), "456", "team-a")

	if reqErr.Err == nil {
		t.Fatal("expected error for 400, got nil")
	}
	if reqErr.StatusCode != http.StatusBadRequest {
		t.Errorf("StatusCode = %d, want %d", reqErr.StatusCode, http.StatusBadRequest)
	}
}

func TestClient_AssociateLinkBrandingSubuser_MissingArgs(t *testing.T) {
	client := sendgrid.NewClient("api-key", "http://localhost", "")

	if _, reqErr := client.AssociateLinkBrandingSubuser(context.Background(), "", "team-a"); reqErr.Err == nil {
		t.Error("expected error for empty link ID")
	}
	if _, reqErr := client.AssociateLinkBrandingSubuser(context.Background(), "456", ""); reqErr.Err == nil {
		t.Error("expected error for empty username")
	}
}

func TestClient_ReadLinkBrandingSubuser(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}
		if got := r.URL.Query().Get("username"); got != "team a" {
			t.Errorf("username query = %q, want %q", got, "team a")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":456,"domain":"example.com","subdomain":"click","valid":true}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	link, reqErr := client.ReadLinkBrandingSubuser(context.Background(), "team a")

	if reqErr.Err != nil {
		t.Fatalf("unexpected error: %v", reqErr.Err)
	}
	if link.ID != 456 || link.Subdomain != "click" || !link.Valid {
		t.Errorf("unexpected link: %+v", link)
	}
}

// A 2xx answer without a link, whether {} or no body at all, is a link with no ID.
func TestClient_ReadLinkBrandingSubuser_NoLink(t *testing.T) {
	for _, body := range []string{`{}`, ``, "\n"} {
		t.Run(body, func(t *testing.T) {
			teardown := setup()
			defer teardown()
			mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(body))
			})
			client := sendgrid.NewClient("api-key", server.URL, "")

			link, reqErr := client.ReadLinkBrandingSubuser(context.Background(), "team-a")

			if reqErr.Err != nil {
				t.Fatalf("unexpected error: %v", reqErr.Err)
			}
			if link == nil || link.ID != 0 {
				t.Errorf("expected a link with no ID, got %+v", link)
			}
		})
	}
}

func TestClient_ReadLinkBrandingSubuser_NotFound(t *testing.T) {
	teardown := setup()
	defer teardown()
	mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	})
	client := sendgrid.NewClient("api-key", server.URL, "")

	_, reqErr := client.ReadLinkBrandingSubuser(context.Background(), "team-a")

	if reqErr.Err == nil {
		t.Fatal("expected error for 404, got nil")
	}
	if reqErr.StatusCode != http.StatusNotFound {
		t.Errorf("StatusCode = %d, want %d", reqErr.StatusCode, http.StatusNotFound)
	}
}

func TestClient_ReadLinkBrandingSubuser_MissingUsername(t *testing.T) {
	client := sendgrid.NewClient("api-key", "http://localhost", "")

	if _, reqErr := client.ReadLinkBrandingSubuser(context.Background(), ""); reqErr.Err == nil {
		t.Error("expected error for empty username")
	}
}

func TestClient_DisassociateLinkBrandingSubuser(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{"removed", http.StatusNoContent, false},
		{"already gone", http.StatusNotFound, false},
		{"forbidden", http.StatusForbidden, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			teardown := setup()
			defer teardown()
			mux.HandleFunc("/whitelabel/links/subuser", func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete {
					t.Errorf("expected DELETE, got %s", r.Method)
				}
				if got := r.URL.Query().Get("username"); got != "team a" {
					t.Errorf("username query = %q, want %q", got, "team a")
				}
				w.WriteHeader(tt.status)
			})
			client := sendgrid.NewClient("api-key", server.URL, "")

			_, reqErr := client.DisassociateLinkBrandingSubuser(context.Background(), "team a")

			if (reqErr.Err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", reqErr.Err, tt.wantErr)
			}
		})
	}
}

func TestClient_DisassociateLinkBrandingSubuser_MissingUsername(t *testing.T) {
	client := sendgrid.NewClient("api-key", "http://localhost", "")

	if _, reqErr := client.DisassociateLinkBrandingSubuser(context.Background(), ""); reqErr.Err == nil {
		t.Error("expected error for empty username")
	}
}
