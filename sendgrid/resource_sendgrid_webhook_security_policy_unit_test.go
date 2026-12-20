package sendgrid

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func setupWebhookSecurityPolicyMockServer(handler http.Handler) (*httptest.Server, *Config) {
	server := httptest.NewServer(handler)
	config := &Config{
		APIKey: "test-api-key",
		Host:   server.URL,
	}
	return server, config
}

func TestWebhookSecurityPolicyRead_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/user/webhooks/security/policies/pol-123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"policy":{
				"id":"pol-123",
				"name":"My Policy",
				"oauth":{
					"client_id":"client-abc",
					"token_url":"https://example.com/token",
					"scopes":["webhook.read"]
				},
				"signature":{
					"public_key":"pk-xyz"
				}
			}
		}`))
	})

	server, config := setupWebhookSecurityPolicyMockServer(mux)
	defer server.Close()

	r := resourceSendgridWebhookSecurityPolicy()
	d := r.TestResourceData()
	d.SetId("pol-123")

	diags := resourceSendgridWebhookSecurityPolicyRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}
	if d.Get("name") != "My Policy" {
		t.Errorf("Read() name = %v, want %q", d.Get("name"), "My Policy")
	}

	// Check oauth block
	oauthList := d.Get("oauth").([]interface{})
	if len(oauthList) != 1 {
		t.Fatalf("Read() oauth length = %d, want 1", len(oauthList))
	}
	oauth := oauthList[0].(map[string]interface{})
	if oauth["client_id"] != "client-abc" {
		t.Errorf("Read() oauth.client_id = %v, want %q", oauth["client_id"], "client-abc")
	}
	if oauth["token_url"] != "https://example.com/token" {
		t.Errorf("Read() oauth.token_url = %v, want %q", oauth["token_url"], "https://example.com/token")
	}

	// Check signature block
	sigList := d.Get("signature").([]interface{})
	if len(sigList) != 1 {
		t.Fatalf("Read() signature length = %d, want 1", len(sigList))
	}
	sig := sigList[0].(map[string]interface{})
	if sig["public_key"] != "pk-xyz" {
		t.Errorf("Read() signature.public_key = %v, want %q", sig["public_key"], "pk-xyz")
	}
	if sig["enabled"] != true {
		t.Errorf("Read() signature.enabled = %v, want true", sig["enabled"])
	}
}

func TestWebhookSecurityPolicyRead_NotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/user/webhooks/security/policies/pol-missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	})

	server, config := setupWebhookSecurityPolicyMockServer(mux)
	defer server.Close()

	r := resourceSendgridWebhookSecurityPolicy()
	d := r.TestResourceData()
	d.SetId("pol-missing")

	diags := resourceSendgridWebhookSecurityPolicyRead(context.Background(), d, config)

	if diags.HasError() {
		t.Fatalf("Read() should not return error for 404, got: %v", diags)
	}
	if d.Id() != "" {
		t.Errorf("Read() should clear ID on 404, got: %s", d.Id())
	}
}

func TestWebhookSecurityPolicyResourceSchema(t *testing.T) {
	r := resourceSendgridWebhookSecurityPolicy()

	// Check name field
	name, ok := r.Schema["name"]
	if !ok {
		t.Fatal("schema missing field \"name\"")
	}
	if !name.Required {
		t.Error("name should be Required")
	}

	// Check oauth block exists
	oauth, ok := r.Schema["oauth"]
	if !ok {
		t.Fatal("schema missing field \"oauth\"")
	}
	if !oauth.Optional {
		t.Error("oauth should be Optional")
	}
	if oauth.MaxItems != 1 {
		t.Errorf("oauth MaxItems = %d, want 1", oauth.MaxItems)
	}
	if !oauth.ForceNew {
		t.Error("oauth should be ForceNew")
	}

	// Check signature block exists
	sig, ok := r.Schema["signature"]
	if !ok {
		t.Fatal("schema missing field \"signature\"")
	}
	if !sig.Optional {
		t.Error("signature should be Optional")
	}
	if sig.MaxItems != 1 {
		t.Errorf("signature MaxItems = %d, want 1", sig.MaxItems)
	}
	if !sig.ForceNew {
		t.Error("signature should be ForceNew")
	}

	if r.Importer == nil {
		t.Error("resource should have an Importer configured")
	}
}

// fakeLaggingPolicies serves one policy the way SendGrid does: a change or a
// removal shows on GET only after a few more reads.
type fakeLaggingPolicies struct {
	name    string // what GET serves
	pending string // what it serves after lag more reads, "" for removed
	lag     int
	patches int
	deletes int
}

func (f *fakeLaggingPolicies) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		if f.lag > 0 {
			f.lag--
		} else {
			f.name = f.pending
		}

		if f.name == "" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"the requested policy could not be found"}`))

			return
		}

		_, _ = fmt.Fprintf(w, `{"policy":{"id":"p1","name":%q,"signature":{"public_key":"k"}}}`, f.name)
	})
	mux.HandleFunc("PATCH /user/webhooks/security/policies/p1", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.patches++
		f.pending = body.Name
		_, _ = fmt.Fprintf(w, `{"policy":{"id":"p1","name":%q}}`, body.Name)
	})
	mux.HandleFunc("DELETE /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		f.deletes++
		f.pending = ""
		_, _ = w.Write([]byte(`{"policy":null}`))
	})

	return mux
}

func existingWebhookSecurityPolicy(name string) *schema.ResourceData {
	d := resourceSendgridWebhookSecurityPolicy().TestResourceData()
	d.SetId("p1")
	_ = d.Set("name", name)
	_ = d.Set("signature", []interface{}{map[string]interface{}{"enabled": true}})

	return d
}

// A rename SendGrid serves only after a moment must still reach state.
func TestWebhookSecurityPolicyUpdate_WaitsForRename(t *testing.T) {
	api := &fakeLaggingPolicies{name: "old", pending: "old", lag: 3}
	server, config := setupWebhookSecurityPolicyMockServer(api.mux())
	defer server.Close()

	d := existingWebhookSecurityPolicy("new")

	if diags := resourceSendgridWebhookSecurityPolicyUpdate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Update() returned unexpected error: %v", diags)
	}
	if api.patches != 1 || d.Get("name") != "new" {
		t.Errorf("Update() sent %d PATCH and left name %v, want 1 and new", api.patches, d.Get("name"))
	}
}

// Delete returns once SendGrid no longer serves the policy.
func TestWebhookSecurityPolicyDelete_WaitsForRemoval(t *testing.T) {
	api := &fakeLaggingPolicies{name: "p", pending: "p", lag: 3}
	server, config := setupWebhookSecurityPolicyMockServer(api.mux())
	defer server.Close()

	d := existingWebhookSecurityPolicy("p")

	if diags := resourceSendgridWebhookSecurityPolicyDelete(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Delete() returned unexpected error: %v", diags)
	}
	if api.deletes != 1 || api.name != "" {
		t.Errorf("Delete() sent %d DELETE and SendGrid still serves %q", api.deletes, api.name)
	}
}

// A change SendGrid never serves is an error, not a silent success.
func TestWebhookSecurityPolicyUpdate_ChangeNeverServed(t *testing.T) {
	previous := webhookSecurityPolicyConsistencyTimeout
	webhookSecurityPolicyConsistencyTimeout = time.Second
	defer func() { webhookSecurityPolicyConsistencyTimeout = previous }()

	api := &fakeLaggingPolicies{name: "old", pending: "old", lag: 1000}
	server, config := setupWebhookSecurityPolicyMockServer(api.mux())
	defer server.Close()

	d := existingWebhookSecurityPolicy("new")

	diags := resourceSendgridWebhookSecurityPolicyUpdate(context.Background(), d, config)
	if !diags.HasError() || !strings.Contains(diags[0].Summary, "did not report the change") {
		t.Fatalf("Update() = %v, want an error about the change not being reported", diags)
	}
}

// One read with the change, followed by stale ones, is not enough.
func TestWebhookSecurityPolicyUpdate_ReplicasDisagree(t *testing.T) {
	answers := []string{"new", "old", "old", "new", "new", "new"}
	reads := 0
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		name := answers[len(answers)-1]
		if reads < len(answers) {
			name = answers[reads]
		}
		reads++
		_, _ = fmt.Fprintf(w, `{"policy":{"id":"p1","name":%q,"signature":{"public_key":"k"}}}`, name)
	})
	mux.HandleFunc("PATCH /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"policy":{"id":"p1","name":"new"}}`))
	})

	server, config := setupWebhookSecurityPolicyMockServer(mux)
	defer server.Close()

	d := existingWebhookSecurityPolicy("new")

	if diags := resourceSendgridWebhookSecurityPolicyUpdate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Update() returned unexpected error: %v", diags)
	}
	// The policy written to state is the one confirmed on the last of the
	// agreeing reads: one more read could reach a stale replica again.
	if reads != 6 || d.Get("name") != "new" {
		t.Errorf("Update() returned after %d reads with name %v, want 6 and new", reads, d.Get("name"))
	}
}

// A change that keeps the name is waited for as well: stale replicas serve the
// previous OAuth settings under the same name.
func TestWebhookSecurityPolicyUpdate_WaitsForOAuthChange(t *testing.T) {
	stale := 3
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		client := "new-client"
		if stale > 0 {
			stale--
			client = "old-client"
		}

		_, _ = fmt.Fprintf(w, `{"policy":{"id":"p1","name":"p","oauth":{"client_id":%q,`+
			`"token_url":"https://idp.example.com/token","scopes":["b","a"]}}}`, client)
	})
	mux.HandleFunc("PATCH /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"policy":{"id":"p1","name":"p"}}`))
	})

	server, config := setupWebhookSecurityPolicyMockServer(mux)
	defer server.Close()

	d := resourceSendgridWebhookSecurityPolicy().TestResourceData()
	d.SetId("p1")
	_ = d.Set("name", "p")
	_ = d.Set("oauth", []interface{}{map[string]interface{}{
		"client_id": "new-client", "client_secret": "secret",
		"token_url": "https://idp.example.com/token", "scopes": []interface{}{"a", "b"},
	}})

	if diags := resourceSendgridWebhookSecurityPolicyUpdate(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Update() returned unexpected error: %v", diags)
	}

	if stale != 0 || d.Get("oauth.0.client_id") != "new-client" || d.Get("oauth.0.client_secret") != "secret" {
		t.Errorf("Update() left oauth %v after %d stale reads unread", d.Get("oauth"), stale)
	}
}

func TestWebhookSecurityPolicyMatches(t *testing.T) {
	served := &sendgrid.WebhookSecurityPolicyResponse{Policy: sendgrid.WebhookSecurityPolicyResult{
		Name:      "p",
		OAuth:     &sendgrid.WebhookOAuthPolicyResponse{ClientID: "c", TokenURL: "u", Scopes: []string{"b", "a"}},
		Signature: &sendgrid.WebhookSignatureKeysResponse{PublicKey: "k"},
	}}
	oauth := map[string]interface{}{"client_id": "c", "token_url": "u", "scopes": []interface{}{"a", "b"}}
	on := map[string]interface{}{"enabled": true}
	off := map[string]interface{}{"enabled": false}

	tests := []struct {
		name      string
		policy    string
		oauth     map[string]interface{}
		signature map[string]interface{}
		want      bool
	}{
		{"everything matches", "p", oauth, on, true},
		{"blocks left out are not compared", "p", nil, nil, true},
		{"other name", "q", oauth, on, false},
		{"other client", "p", map[string]interface{}{"client_id": "x", "token_url": "u", "scopes": []interface{}{"a", "b"}}, on, false},
		{"other token URL", "p", map[string]interface{}{"client_id": "c", "token_url": "x", "scopes": []interface{}{"a", "b"}}, on, false},
		{"other scopes", "p", map[string]interface{}{"client_id": "c", "token_url": "u", "scopes": []interface{}{"a"}}, on, false},
		{"signature still on", "p", oauth, off, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := webhookSecurityPolicyMatches(served, tt.policy, tt.oauth, tt.signature); got != tt.want {
				t.Errorf("webhookSecurityPolicyMatches() = %t, want %t", got, tt.want)
			}
		})
	}

	if webhookSecurityPolicyMatches(nil, "p", nil, nil) {
		t.Error("a policy SendGrid does not serve must not match")
	}
}

// SendGrid serving the OAuth scopes in another order must not plan a new
// policy: oauth forces replacement, and scopes is a list.
func TestWebhookSecurityPolicyRead_ScopeOrderKept(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/webhooks/security/policies/p1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"policy":{"id":"p1","name":"p","oauth":{"client_id":"c",` +
			`"token_url":"https://idp.example.com/token","scopes":["b","a"]}}}`))
	})

	server, config := setupWebhookSecurityPolicyMockServer(mux)
	defer server.Close()

	r := resourceSendgridWebhookSecurityPolicy()
	d := r.Data(&terraform.InstanceState{ID: "p1", Attributes: map[string]string{
		"id": "p1", "name": "p", "oauth.#": "1", "oauth.0.client_id": "c", "oauth.0.client_secret": "secret",
		"oauth.0.token_url": "https://idp.example.com/token", "oauth.0.scopes.#": "2",
		"oauth.0.scopes.0": "a", "oauth.0.scopes.1": "b",
	}})

	if diags := resourceSendgridWebhookSecurityPolicyRead(context.Background(), d, config); diags.HasError() {
		t.Fatalf("Read() returned unexpected error: %v", diags)
	}

	config2 := map[string]interface{}{
		"name": "p",
		"oauth": []interface{}{map[string]interface{}{
			"client_id": "c", "client_secret": "secret", "token_url": "https://idp.example.com/token",
			"scopes": []interface{}{"a", "b"},
		}},
	}

	diff, err := r.Diff(context.Background(), d.State(), terraform.NewResourceConfigRaw(config2), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}

	if diff != nil && (diff.RequiresNew() || len(diff.Attributes) > 0) {
		t.Errorf("a reordered response planned %v", diff.Attributes)
	}
}

func TestKeepScopeOrder(t *testing.T) {
	state := map[string]interface{}{"scopes": []interface{}{"a", "b"}}

	if got := keepScopeOrder(state, []string{"b", "a"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("same scopes reordered: got %v, want the order in state", got)
	}
	if got := keepScopeOrder(state, []string{"b", "c"}); !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("changed scopes: got %v, want what SendGrid served", got)
	}
	if got := keepScopeOrder(nil, []string{"b", "a"}); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("nothing in state: got %v, want what SendGrid served", got)
	}
}

// The deadline covers the requests too: a read that hangs does not hold the
// operation past it, and an answer that comes after it does not count.
func TestWebhookSecurityPolicyWait_DeadlineCoversRequests(t *testing.T) {
	previous := webhookSecurityPolicyConsistencyTimeout
	webhookSecurityPolicyConsistencyTimeout = 300 * time.Millisecond
	defer func() { webhookSecurityPolicyConsistencyTimeout = previous }()

	release := make(chan struct{})
	defer close(release)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/webhooks/security/policies/p1", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}

		_, _ = w.Write([]byte(`{"policy":{"id":"p1","name":"new","signature":{"public_key":"k"}}}`))
	})

	server, config := setupWebhookSecurityPolicyMockServer(mux)
	defer server.Close()

	start := time.Now()
	_, err := waitForWebhookSecurityPolicy(context.Background(), config.NewClient(""), "p1",
		func(p *sendgrid.WebhookSecurityPolicyResponse) bool { return p != nil })

	if err == nil || !strings.Contains(err.Error(), "did not report the change") {
		t.Errorf("wait = %v, want the deadline error", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("wait took %s, want it to end at the deadline", elapsed)
	}
}
