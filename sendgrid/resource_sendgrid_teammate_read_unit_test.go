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
	}{
		{"server error", []int{http.StatusInternalServerError}, true, true, true},
		{"rate limited, then read", []int{http.StatusTooManyRequests}, true, false, true},
		{"read, no invitation", nil, false, false, false},
		{"list endpoint answers 404", []int{http.StatusNotFound}, true, true, true},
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
