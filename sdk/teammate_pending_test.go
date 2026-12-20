package sendgrid_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
)

// The error for a missing invitation names the address looked for and nothing
// else: other invitations' addresses and tokens would reach diagnostics.
func TestReadPendingUser_ErrorLeaksNoInvitations(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /teammates/pending", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":[{"token":"secret-token-1","pending_id":"secret-pending-1",` +
			`"email":"someone-else@example.com"}]}`))
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := sendgrid.NewClient("api-key", server.URL, "")

	_, err := client.ReadPendingUser(context.Background(), "invitee@example.com")
	if !errors.Is(err.Err, sendgrid.ErrPendingUserNotFound) || err.StatusCode != http.StatusNotFound {
		t.Fatalf("ReadPendingUser() = %v (HTTP %d), want ErrPendingUserNotFound", err.Err, err.StatusCode)
	}

	for _, secret := range []string{"secret-token-1", "secret-pending-1", "someone-else@example.com"} {
		if strings.Contains(err.Err.Error(), secret) {
			t.Errorf("the error exposes %q: %v", secret, err.Err)
		}
	}

	_, err = client.ReadUser(context.Background(), "invitee@example.com")
	for _, secret := range []string{"secret-token-1", "secret-pending-1", "someone-else@example.com"} {
		if err.Err != nil && strings.Contains(err.Err.Error(), secret) {
			t.Errorf("ReadUser() exposes %q: %v", secret, err.Err)
		}
	}
}
