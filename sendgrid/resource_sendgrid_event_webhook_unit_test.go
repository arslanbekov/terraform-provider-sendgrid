package sendgrid

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const (
	testWebhookID  = "wh-1"
	testPublicKey  = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEexample"
	testWebhookURL = "https://sendgrid.example.com/events"
)

// fakeSendgrid is a stateful stand-in for the parts of the SendGrid API that the
// event webhook resource talks to. It only answers on the paths SendGrid documents
// (PATCH and GET /v3/user/webhooks/event/settings/signed/{id}); any other path is
// recorded and answered with 404, so a provider that builds a different path fails.
type fakeSendgrid struct {
	mu       sync.Mutex
	signed   bool
	requests []string // "METHOD path"
	unknown  []string // requests that matched no documented route
}

func (f *fakeSendgrid) key() string {
	if f.signed {
		return testPublicKey
	}
	return ""
}

func (f *fakeSendgrid) webhookJSON() map[string]any {
	return map[string]any{
		"id": testWebhookID, "enabled": false, "url": testWebhookURL, "friendly_name": "test",
		"group_resubscribe": true, "delivered": true, "group_unsubscribe": true, "spam_report": true,
		"bounce": true, "deferred": true, "unsubscribe": true, "processed": true, "open": false,
		"click": false, "dropped": true,
	}
}

func (f *fakeSendgrid) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	route := r.Method + " " + r.URL.Path
	f.requests = append(f.requests, route)
	w.Header().Set("Content-Type", "application/json")

	respond := func(v any) {
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(v)
	}

	switch route {
	case "GET /user/webhooks/event/settings/all":
		respond(map[string]any{"webhooks": []any{f.webhookJSON()}, "max_allowed": 5})
	case "POST /user/webhooks/event/settings", "PATCH /user/webhooks/event/settings/" + testWebhookID:
		respond(f.webhookJSON())
	case "PATCH /user/webhooks/event/settings/signed/" + testWebhookID:
		var body struct {
			Enabled bool `json:"enabled"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.signed = body.Enabled
		respond(map[string]any{"id": testWebhookID, "public_key": f.key()})
	case "GET /user/webhooks/event/settings/signed/" + testWebhookID:
		respond(map[string]any{"public_key": f.key()})
	default:
		f.unknown = append(f.unknown, route)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
	}
}

func newFakeSendgrid(t *testing.T) (*fakeSendgrid, *Config) {
	t.Helper()
	fake := &fakeSendgrid{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return fake, &Config{APIKey: "test-api-key", Host: server.URL}
}

func (f *fakeSendgrid) assertNoUnknownRequests(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.unknown) > 0 {
		t.Errorf("provider called paths SendGrid does not document: %v", f.unknown)
	}
}

// webhookConfig is the full user configuration, so that schema defaults do not
// produce unrelated diffs.
func webhookConfig(signed bool) *terraform.ResourceConfig {
	return terraform.NewResourceConfigRaw(map[string]any{
		"enabled": false, "url": testWebhookURL, "friendly_name": "test",
		"group_resubscribe": true, "delivered": true, "group_unsubscribe": true, "spam_report": true,
		"bounce": true, "deferred": true, "unsubscribe": true, "processed": true, "open": false,
		"click": false, "dropped": true, "signed": signed,
	})
}

// webhookState is the prior state as the provider's Read leaves it.
func webhookState(signed bool, publicKey string) *terraform.InstanceState {
	b := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}
	return &terraform.InstanceState{
		ID: testWebhookID,
		Attributes: map[string]string{
			"id": testWebhookID, "enabled": "false", "url": testWebhookURL, "friendly_name": "test",
			"group_resubscribe": "true", "delivered": "true", "group_unsubscribe": "true",
			"spam_report": "true", "bounce": "true", "deferred": "true", "unsubscribe": "true",
			"processed": "true", "open": "false", "click": "false", "dropped": "true",
			"signed": b(signed), "public_key": publicKey,
		},
	}
}

// Enabling signing on an existing webhook (signed false -> true) must plan
// public_key as "known after apply". Otherwise Terraform plans the old empty
// value, and anything that reads public_key in the same run (a Secret, a
// postcondition) sees an empty string.
func TestEventWebhookPlan_EnablingSigningMarksPublicKeyUnknown(t *testing.T) {
	r := resourceSendgridEventWebhook()

	diff, err := r.Diff(context.Background(), webhookState(false, ""), webhookConfig(true), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if diff == nil {
		t.Fatal("Diff() = nil, want a diff for signed false -> true")
	}
	if a, ok := diff.Attributes["signed"]; !ok || a.New != "true" {
		t.Fatalf("Diff() signed attribute = %+v, want New=true", a)
	}
	attr, ok := diff.Attributes["public_key"]
	if !ok {
		t.Fatalf("Diff() has no public_key entry: public_key would be planned as the old empty value, got attributes %v", diff.Attributes)
	}
	if !attr.NewComputed {
		t.Errorf("Diff() public_key = %+v, want NewComputed=true", attr)
	}
}

// Disabling signing invalidates the key pair, so the key must be re-read.
func TestEventWebhookPlan_DisablingSigningMarksPublicKeyUnknown(t *testing.T) {
	r := resourceSendgridEventWebhook()

	diff, err := r.Diff(context.Background(), webhookState(true, testPublicKey), webhookConfig(false), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if !publicKeyIsUnknown(diff) {
		t.Errorf("Diff() public_key = %+v, want NewComputed=true", publicKeyDiff(diff))
	}
}

// unknownConfigValue is the sentinel the SDK uses for a value that is not known
// at plan time, for example one that comes from another resource in the same run.
const unknownConfigValue = "74D93920-ED26-11E3-AC10-0800200C9A66"

// When signed is not known at plan time, whether it changes is not known either.
// public_key must then be planned as unknown too. Otherwise a reference to it in
// the same run would see the stale value.
func TestEventWebhookPlan_UnknownSignedMarksPublicKeyUnknown(t *testing.T) {
	r := resourceSendgridEventWebhook()

	cfg := terraform.NewResourceConfigRaw(map[string]any{
		"enabled": false, "url": testWebhookURL, "friendly_name": "test",
		"group_resubscribe": true, "delivered": true, "group_unsubscribe": true, "spam_report": true,
		"bounce": true, "deferred": true, "unsubscribe": true, "processed": true, "open": false,
		"click": false, "dropped": true, "signed": unknownConfigValue,
	})

	diff, err := r.Diff(context.Background(), webhookState(false, ""), cfg, nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if !publicKeyIsUnknown(diff) {
		t.Errorf("Diff() public_key = %+v, want NewComputed=true", publicKeyDiff(diff))
	}
}

// An unchanged signed webhook keeps its key: no diff, in particular none on public_key.
func TestEventWebhookPlan_SignedUnchangedHasNoDiff(t *testing.T) {
	r := resourceSendgridEventWebhook()

	diff, err := r.Diff(context.Background(), webhookState(true, testPublicKey), webhookConfig(true), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if diff != nil && !diff.Empty() {
		t.Errorf("Diff() = %+v, want no diff", diff.Attributes)
	}
}

// Signing off with an empty key must not produce a permanent diff.
func TestEventWebhookPlan_SigningOffHasNoPermanentDiff(t *testing.T) {
	r := resourceSendgridEventWebhook()

	diff, err := r.Diff(context.Background(), webhookState(false, ""), webhookConfig(false), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if diff != nil && !diff.Empty() {
		t.Errorf("Diff() = %+v, want no diff", diff.Attributes)
	}
}

// signed is optional. Leaving it out of the configuration, with signing off in
// state, must not produce a diff.
func TestEventWebhookPlan_SignedOmittedHasNoPermanentDiff(t *testing.T) {
	r := resourceSendgridEventWebhook()

	cfg := terraform.NewResourceConfigRaw(map[string]any{
		"enabled": false, "url": testWebhookURL, "friendly_name": "test",
		"group_resubscribe": true, "delivered": true, "group_unsubscribe": true, "spam_report": true,
		"bounce": true, "deferred": true, "unsubscribe": true, "processed": true, "open": false,
		"click": false, "dropped": true,
	})

	diff, err := r.Diff(context.Background(), webhookState(false, ""), cfg, nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if diff != nil && !diff.Empty() {
		t.Errorf("Diff() = %+v, want no diff", diff.Attributes)
	}
}

// A new resource always plans every computed attribute as unknown; signing on
// create must keep doing so.
func TestEventWebhookPlan_CreateSignedMarksPublicKeyUnknown(t *testing.T) {
	r := resourceSendgridEventWebhook()

	diff, err := r.Diff(context.Background(), nil, webhookConfig(true), nil)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	if !publicKeyIsUnknown(diff) {
		t.Errorf("Diff() public_key = %+v, want NewComputed=true", publicKeyDiff(diff))
	}
}

// Update with signed false -> true must PATCH and read the documented
// /settings/signed/{id} path, and store the key that SendGrid returns.
func TestEventWebhookUpdate_EnablingSigningUsesDocumentedPathAndStoresKey(t *testing.T) {
	fake, config := newFakeSendgrid(t)
	r := resourceSendgridEventWebhook()
	ctx := context.Background()

	state := webhookState(false, "")
	diff, err := r.Diff(ctx, state, webhookConfig(true), config)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	newState, diags := r.Apply(ctx, state, diff, config)
	if diags.HasError() {
		t.Fatalf("Apply() error: %v", diags)
	}

	fake.assertNoUnknownRequests(t)
	if got := newState.Attributes["public_key"]; got != testPublicKey {
		t.Errorf("state public_key = %q, want %q", got, testPublicKey)
	}
	if got := newState.Attributes["signed"]; got != "true" {
		t.Errorf("state signed = %q, want true", got)
	}
	assertRequested(t, fake, "PATCH /user/webhooks/event/settings/signed/"+testWebhookID)
	assertRequested(t, fake, "GET /user/webhooks/event/settings/signed/"+testWebhookID)
}

// Create with signed = true takes the same signing path.
func TestEventWebhookCreate_SignedUsesDocumentedPathAndStoresKey(t *testing.T) {
	fake, config := newFakeSendgrid(t)
	r := resourceSendgridEventWebhook()
	ctx := context.Background()

	diff, err := r.Diff(ctx, nil, webhookConfig(true), config)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	newState, diags := r.Apply(ctx, nil, diff, config)
	if diags.HasError() {
		t.Fatalf("Apply() error: %v", diags)
	}

	fake.assertNoUnknownRequests(t)
	if got := newState.Attributes["public_key"]; got != testPublicKey {
		t.Errorf("state public_key = %q, want %q", got, testPublicKey)
	}
	assertRequested(t, fake, "PATCH /user/webhooks/event/settings/signed/"+testWebhookID)
}

// Signing turned off: SendGrid answers 200 with an empty key; state follows and
// the next plan is empty.
func TestEventWebhookUpdate_DisablingSigningStoresEmptyKey(t *testing.T) {
	fake, config := newFakeSendgrid(t)
	fake.signed = true
	r := resourceSendgridEventWebhook()
	ctx := context.Background()

	state := webhookState(true, testPublicKey)
	diff, err := r.Diff(ctx, state, webhookConfig(false), config)
	if err != nil {
		t.Fatalf("Diff() error: %v", err)
	}
	newState, diags := r.Apply(ctx, state, diff, config)
	if diags.HasError() {
		t.Fatalf("Apply() error: %v", diags)
	}

	fake.assertNoUnknownRequests(t)
	if got := newState.Attributes["public_key"]; got != "" {
		t.Errorf("state public_key = %q, want empty", got)
	}
	if got := newState.Attributes["signed"]; got != "false" {
		t.Errorf("state signed = %q, want false", got)
	}

	next, err := r.Diff(ctx, newState, webhookConfig(false), config)
	if err != nil {
		t.Fatalf("second Diff() error: %v", err)
	}
	if next != nil && !next.Empty() {
		t.Errorf("second Diff() = %+v, want no diff", next.Attributes)
	}
}

func publicKeyDiff(diff *terraform.InstanceDiff) *terraform.ResourceAttrDiff {
	if diff == nil {
		return nil
	}
	return diff.Attributes["public_key"]
}

func publicKeyIsUnknown(diff *terraform.InstanceDiff) bool {
	attr := publicKeyDiff(diff)
	return attr != nil && attr.NewComputed
}

func assertRequested(t *testing.T, f *fakeSendgrid, route string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, got := range f.requests {
		if got == route {
			return
		}
	}
	t.Errorf("expected request %q, got %v", route, f.requests)
}
