package sendgrid

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func resourceSendgridWebhookSecurityPolicy() *schema.Resource {
	return &schema.Resource{
		Description:   "Manages a SendGrid webhook security policy. Security policies provide authentication mechanisms for webhooks, including OAuth and signature verification.",
		CreateContext: resourceSendgridWebhookSecurityPolicyCreate,
		ReadContext:   resourceSendgridWebhookSecurityPolicyRead,
		UpdateContext: resourceSendgridWebhookSecurityPolicyUpdate,
		DeleteContext: resourceSendgridWebhookSecurityPolicyDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},
		Schema: map[string]*schema.Schema{
			"name": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "The name of the webhook security policy.",
			},
			"oauth": {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				ForceNew:    true,
				Description: "OAuth configuration for webhook authentication. Can be used together with signature.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"client_id": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "The OAuth client ID.",
						},
						"client_secret": {
							Type:        schema.TypeString,
							Required:    true,
							Sensitive:   true,
							Description: "The OAuth client secret. This value is sensitive and will not be displayed in logs.",
						},
						"token_url": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "The OAuth token URL.",
						},
						"scopes": {
							Type:        schema.TypeList,
							Elem:        &schema.Schema{Type: schema.TypeString},
							Required:    true,
							Description: "List of OAuth scopes required for webhook access.",
						},
					},
				},
				AtLeastOneOf: []string{"oauth", "signature"},
			},
			"signature": {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				ForceNew:    true,
				Description: "Signature configuration for webhook authentication. Can be used together with oauth.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"enabled": {
							Type:        schema.TypeBool,
							Required:    true,
							Description: "Whether signature verification is enabled for this webhook security policy.",
						},
						"public_key": {
							Type:        schema.TypeString,
							Computed:    true,
							Optional:    true,
							Description: "The public key used for signature verification. This is computed by SendGrid when signature is enabled.",
						},
					},
				},
				AtLeastOneOf: []string{"oauth", "signature"},
			},
		},
	}
}

func resourceSendgridWebhookSecurityPolicyCreate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	name := d.Get("name").(string)

	var oauth map[string]interface{}
	if v, ok := d.GetOk("oauth"); ok {
		oauthList := v.([]interface{})
		if len(oauthList) > 0 && oauthList[0] != nil {
			oauth = oauthList[0].(map[string]interface{})
		}
	}

	var signature map[string]interface{}
	if v, ok := d.GetOk("signature"); ok {
		sigList := v.([]interface{})
		if len(sigList) > 0 && sigList[0] != nil {
			signature = sigList[0].(map[string]interface{})
		}
	}

	parseWebhookStruct, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.CreateWebhookSecurityPolicy(ctx, name, oauth, signature)
	})

	if err != nil {
		return diag.FromErr(err)
	}

	securityPolicy := parseWebhookStruct.(*sendgrid.WebhookSecurityPolicyResponse)
	d.SetId(securityPolicy.Policy.ID)

	return confirmWebhookSecurityPolicy(ctx, d, c, name, oauth, signature)
}

func resourceSendgridWebhookSecurityPolicyRead(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	webhook, err := c.ReadWebhookSecurityPolicy(ctx, d.Id())
	if err.Err != nil {
		if err.StatusCode == http.StatusNotFound {
			d.SetId("")
			return nil
		}
		return diag.FromErr(err.Err)
	}

	setWebhookSecurityPolicy(d, webhook)

	return nil
}

// setWebhookSecurityPolicy writes a policy as SendGrid returned it into state.
// The OAuth client secret is never returned, so the one in state is kept.
func setWebhookSecurityPolicy(d *schema.ResourceData, webhook *sendgrid.WebhookSecurityPolicyResponse) {
	//nolint:errcheck
	d.Set("name", webhook.Policy.Name)

	if webhook.Policy.OAuth != nil {
		var existingOAuth map[string]interface{}
		if v, ok := d.GetOk("oauth"); ok {
			oauthList := v.([]interface{})
			if len(oauthList) > 0 && oauthList[0] != nil {
				existingOAuth = oauthList[0].(map[string]interface{})
			}
		}

		oauthMap := map[string]interface{}{
			"client_id": webhook.Policy.OAuth.ClientID,
			"token_url": webhook.Policy.OAuth.TokenURL,
			"scopes":    keepScopeOrder(existingOAuth, webhook.Policy.OAuth.Scopes),
		}

		if existingOAuth != nil {
			if clientSecret, exists := existingOAuth["client_secret"]; exists {
				oauthMap["client_secret"] = clientSecret
			}
		}

		//nolint:errcheck
		d.Set("oauth", []interface{}{oauthMap})
	} else {
		//nolint:errcheck
		d.Set("oauth", []interface{}{})
	}

	if webhook.Policy.Signature != nil {
		signatureMap := map[string]interface{}{
			"enabled": webhook.Policy.Signature.PublicKey != "",
		}

		if webhook.Policy.Signature.PublicKey != "" {
			signatureMap["public_key"] = webhook.Policy.Signature.PublicKey
		}

		//nolint:errcheck
		d.Set("signature", []interface{}{signatureMap})
	} else {
		if v, ok := d.GetOk("signature"); ok {
			//nolint:errcheck
			d.Set("signature", v)
		} else {
			//nolint:errcheck
			d.Set("signature", []interface{}{})
		}
	}
}

func resourceSendgridWebhookSecurityPolicyUpdate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	name := d.Get("name").(string)

	var oauth map[string]interface{}
	if v, ok := d.GetOk("oauth"); ok {
		oauthList := v.([]interface{})
		if len(oauthList) > 0 && oauthList[0] != nil {
			oauth = oauthList[0].(map[string]interface{})
		}
	}

	var signature map[string]interface{}
	if v, ok := d.GetOk("signature"); ok {
		sigList := v.([]interface{})
		if len(sigList) > 0 && sigList[0] != nil {
			signature = sigList[0].(map[string]interface{})
		}
	}

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return nil, c.UpdateWebhookSecurityPolicy(ctx, d.Id(), name, oauth, signature)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return confirmWebhookSecurityPolicy(ctx, d, c, name, oauth, signature)
}

func resourceSendgridWebhookSecurityPolicyDelete(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.DeleteWebhookSecurityPolicy(ctx, d.Id())
	})
	if err != nil {
		return diag.FromErr(err)
	}

	if _, err := waitForWebhookSecurityPolicy(ctx, c, d.Id(), func(p *sendgrid.WebhookSecurityPolicyResponse) bool {
		return p == nil
	}); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

// webhookSecurityPolicyConsistencyTimeout bounds the wait for SendGrid to serve a
// change it has accepted.
var webhookSecurityPolicyConsistencyTimeout = 60 * time.Second

// webhookSecurityPolicyConsistentReads is how many reads in a row must agree:
// SendGrid answers from several replicas, and one that has the change can be
// followed by one that does not.
const webhookSecurityPolicyConsistentReads = 3

// waitForWebhookSecurityPolicy reads the policy until done accepts it on
// webhookSecurityPolicyConsistentReads reads in a row. done is given nil once
// SendGrid answers 404. For a while after it accepts a create, a change or a
// removal, SendGrid serves the previous state of the policy: read at once, a
// rename was lost from state and a removed policy looked present.
func waitForWebhookSecurityPolicy(
	ctx context.Context,
	c *sendgrid.Client,
	id string,
	done func(*sendgrid.WebhookSecurityPolicyResponse) bool,
) (*sendgrid.WebhookSecurityPolicyResponse, error) {
	// One deadline for the whole wait, requests included: a request that hangs
	// must not hold the operation past it.
	ctx, cancel := context.WithTimeout(ctx, webhookSecurityPolicyConsistencyTimeout)
	defer cancel()

	gaveUp := func() error {
		return fmt.Errorf("SendGrid did not report the change to webhook security policy %s within %s",
			id, webhookSecurityPolicyConsistencyTimeout)
	}

	delay := 250 * time.Millisecond
	agreed := 0

	for {
		policy, err := c.ReadWebhookSecurityPolicy(ctx, id)
		if ctx.Err() != nil {
			// A response that comes after the deadline does not count.
			return nil, gaveUp()
		}

		switch {
		case err.Err == nil && done(policy), err.Err != nil && err.StatusCode == http.StatusNotFound && done(nil):
			agreed++
			if agreed >= webhookSecurityPolicyConsistentReads {
				if err.Err != nil {
					return nil, nil
				}

				return policy, nil
			}

			delay = 250 * time.Millisecond
		case err.Err != nil && err.StatusCode != http.StatusNotFound && err.StatusCode != http.StatusTooManyRequests:
			return nil, err.Err
		default:
			agreed = 0
		}

		select {
		case <-ctx.Done():
			return nil, gaveUp()
		case <-time.After(delay):
		}

		if agreed == 0 && delay < 2*time.Second {
			delay *= 2
		}
	}
}

// confirmWebhookSecurityPolicy waits until SendGrid serves the policy as
// configured and writes the policy it confirmed into state. Reading it once
// more could hit a replica that does not have the change yet.
func confirmWebhookSecurityPolicy(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	name string,
	oauth map[string]interface{},
	signature map[string]interface{},
) diag.Diagnostics {
	policy, err := waitForWebhookSecurityPolicy(ctx, c, d.Id(), func(p *sendgrid.WebhookSecurityPolicyResponse) bool {
		return webhookSecurityPolicyMatches(p, name, oauth, signature)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	setWebhookSecurityPolicy(d, policy)

	return nil
}

// webhookSecurityPolicyMatches tells whether SendGrid serves every attribute of
// the configuration it can return. The OAuth client secret is never returned.
// A block left out of the configuration is not compared.
func webhookSecurityPolicyMatches(
	p *sendgrid.WebhookSecurityPolicyResponse,
	name string,
	oauth map[string]interface{},
	signature map[string]interface{},
) bool {
	if p == nil || p.Policy.Name != name {
		return false
	}

	if len(oauth) > 0 {
		got := p.Policy.OAuth
		if got == nil || got.ClientID != oauth["client_id"] || got.TokenURL != oauth["token_url"] {
			return false
		}

		want := convertScopes(oauth["scopes"])
		have := slices.Clone(got.Scopes)
		slices.Sort(want)
		slices.Sort(have)

		if !slices.Equal(want, have) {
			return false
		}
	}

	if len(signature) > 0 {
		enabled, _ := signature["enabled"].(bool)
		if served := p.Policy.Signature != nil && p.Policy.Signature.PublicKey != ""; served != enabled {
			return false
		}
	}

	return true
}

func convertScopes(raw interface{}) []string {
	list, _ := raw.([]interface{})
	scopes := make([]string, 0, len(list))

	for _, scope := range list {
		if s, ok := scope.(string); ok {
			scopes = append(scopes, s)
		}
	}

	return scopes
}

// keepScopeOrder returns the scopes SendGrid served in the order state holds
// them when both name the same scopes. scopes is a list and oauth forces a new
// policy, so a reordered response would otherwise plan a replacement.
func keepScopeOrder(existing map[string]interface{}, served []string) []string {
	known := convertScopes(existing["scopes"])

	a, b := slices.Clone(known), slices.Clone(served)
	slices.Sort(a)
	slices.Sort(b)

	if len(known) > 0 && slices.Equal(a, b) {
		return known
	}

	return served
}
