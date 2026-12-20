package sendgrid

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// A failed lookup of the active teammates is not "the teammate is pending": a
// rate-limited lookup is retried and deletes the active teammate, and any other
// failure is reported as it is, with nothing deleted.
func TestTeammateDelete_LookupFails(t *testing.T) {
	tests := []struct {
		name       string
		listStatus []int // statuses of the teammate list, one per request; 200 after them
		failed     bool
		deleted    []string
	}{
		{"rate limited, then read", []int{http.StatusTooManyRequests}, false, []string{"/teammates/member"}},
		{"server error", []int{http.StatusInternalServerError}, true, nil},
		{"list answers 404", []int{http.StatusNotFound}, true, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls, pendingReads := 0, 0
			var deleted []string

			mux := http.NewServeMux()
			mux.HandleFunc("GET /teammates", func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls <= len(tt.listStatus) {
					w.WriteHeader(tt.listStatus[calls-1])

					return
				}

				_, _ = w.Write([]byte(`{"result":[{"username":"member","email":"member@example.com"}]}`))
			})
			mux.HandleFunc("GET /teammates/pending", func(w http.ResponseWriter, _ *http.Request) {
				pendingReads++
				_, _ = w.Write([]byte(`{"result":[]}`))
			})
			mux.HandleFunc("DELETE /", func(w http.ResponseWriter, r *http.Request) {
				deleted = append(deleted, r.URL.Path)
				w.WriteHeader(http.StatusNoContent)
			})

			server, config := setupTeammateMockServer(mux)
			defer server.Close()

			d := resourceSendgridTeammate().Data(&terraform.InstanceState{
				ID: "member@example.com",
				Attributes: map[string]string{
					"id": "member@example.com", "email": "member@example.com", "is_admin": "false",
					"is_sso": "false", "user_status": "active", "scopes.#": "1", "scopes.0": "mail.send",
				},
			})
			diags := resourceSendgridTeammateDelete(context.Background(), d, config)

			if diags.HasError() != tt.failed {
				t.Fatalf("Delete() = %v, want failure: %t", diags, tt.failed)
			}
			if len(deleted) != len(tt.deleted) || (len(deleted) > 0 && deleted[0] != tt.deleted[0]) {
				t.Errorf("Delete() deleted %v, want %v", deleted, tt.deleted)
			}
			if pendingReads != 0 {
				t.Errorf("Delete() looked in pending invitations %d times, want none", pendingReads)
			}
		})
	}
}

// A teammate that is not active is looked up among the invitations, and only
// that invitation is removed.
func TestTeammateDelete_PendingInvitation(t *testing.T) {
	var deleted []string

	mux := http.NewServeMux()
	mux.HandleFunc("GET /teammates", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":[]}`))
	})
	mux.HandleFunc("GET /teammates/pending", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"token":"token-1","email":"invitee@example.com"}]}`))
	})
	mux.HandleFunc("DELETE /", func(w http.ResponseWriter, r *http.Request) {
		deleted = append(deleted, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	})

	server, config := setupTeammateMockServer(mux)
	defer server.Close()

	d := resourceSendgridTeammate().Data(&terraform.InstanceState{
		ID:         "invitee@example.com",
		Attributes: map[string]string{"id": "invitee@example.com", "email": "invitee@example.com"},
	})
	if diags := resourceSendgridTeammateDelete(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Delete() = %v", diags)
	}

	if len(deleted) != 1 || deleted[0] != "/teammates/pending/token-1" {
		t.Errorf("Delete() deleted %v, want [/teammates/pending/token-1]", deleted)
	}
}
