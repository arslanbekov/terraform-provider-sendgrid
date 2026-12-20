package sendgrid

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// A teammate leaves state only when SendGrid was read and does not have it. A
// failed read of the pending invitations used to pass for "not found".
func TestTeammateRead_PendingListFails(t *testing.T) {
	tests := []struct {
		name    string
		status  []int // statuses of the pending list, one per request; 200 after them
		pending bool  // whether the invitation is pending
		failed  bool
		kept    bool
		reads   int // requests to the pending list
	}{
		{"server error", []int{http.StatusInternalServerError}, true, true, true, 1},
		{"rate limited, then read", []int{http.StatusTooManyRequests}, true, false, true, 2},
		{"read, no invitation", nil, false, false, false, 1},
		{"list endpoint answers 404", []int{http.StatusNotFound}, true, true, true, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			mux := http.NewServeMux()
			mux.HandleFunc("GET /teammates", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"result":[]}`))
			})
			mux.HandleFunc("GET /teammates/pending", func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls <= len(tt.status) {
					w.WriteHeader(tt.status[calls-1])

					return
				}

				if tt.pending {
					_, _ = w.Write([]byte(`{"result":[{"token":"t","email":"invitee@example.com","scopes":["mail.send"]}]}`))

					return
				}

				_, _ = w.Write([]byte(`{"result":[]}`))
			})

			server, config := setupTeammateMockServer(mux)
			defer server.Close()

			d := pendingTeammateState("invitee@example.com")
			diags := resourceSendgridTeammateRead(context.Background(), d, config)

			if diags.HasError() != tt.failed {
				t.Fatalf("Read() = %v, want failure: %t", diags, tt.failed)
			}
			if (d.Id() != "") != tt.kept {
				t.Errorf("Read() left ID %q, want kept: %t", d.Id(), tt.kept)
			}
			if calls != tt.reads {
				t.Errorf("Read() made %d requests to the pending list, want %d", calls, tt.reads)
			}
		})
	}
}

// The same holds for active teammates: a 404 from the list of teammates or
// from the details of one the list named does not confirm that it is gone.
func TestTeammateRead_ActiveLookupFails(t *testing.T) {
	tests := []struct {
		name         string
		listStatus   int
		detailStatus int
	}{
		{"teammate list answers 404", http.StatusNotFound, http.StatusOK},
		{"teammate details answer 404", http.StatusOK, http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pendingReads := 0
			mux := http.NewServeMux()
			mux.HandleFunc("GET /teammates", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.listStatus)
				_, _ = w.Write([]byte(`{"result":[{"username":"member","email":"member@example.com"}]}`))
			})
			mux.HandleFunc("GET /teammates/member", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.detailStatus)
				_, _ = w.Write([]byte(`{"username":"member","email":"member@example.com","user_type":"teammate"}`))
			})
			mux.HandleFunc("GET /teammates/pending", func(w http.ResponseWriter, _ *http.Request) {
				pendingReads++
				_, _ = w.Write([]byte(`{"result":[]}`))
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
			diags := resourceSendgridTeammateRead(context.Background(), d, config)

			if !diags.HasError() {
				t.Errorf("Read() = %v, want an error", diags)
			}
			if d.Id() == "" {
				t.Error("Read() removed the teammate from state")
			}
			if pendingReads != 0 {
				t.Errorf("Read() looked in pending invitations %d times, want none", pendingReads)
			}
		})
	}
}

func pendingTeammateState(email string) *schema.ResourceData {
	return resourceSendgridTeammate().Data(&terraform.InstanceState{
		ID: email,
		Attributes: map[string]string{
			"id": email, "email": email, "is_admin": "false", "is_sso": "false",
			"user_status": "pending", "scopes.#": "1", "scopes.0": "mail.send",
		},
	})
}
