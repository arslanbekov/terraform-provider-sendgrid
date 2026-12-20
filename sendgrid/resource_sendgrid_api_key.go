/*
Provide a resource to manage an API key.
Example Usage
```hcl

	resource "sendgrid_api_key" "api_key" {
		name   = "my-api-key"
		scopes = [
			"mail.send",
			"sender_verification_eligible",
		]
	}

```
Import
An API key can be imported, e.g.
```hcl
$ terraform import sendgrid_api_key.api_key apiKeyID
```
*/
package sendgrid

import (
	"context"
	"net/http"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

func resourceSendgridAPIKey() *schema.Resource {
	return &schema.Resource{
		Description: `Manages a SendGrid API key.

Scopes '2fa_exempt', '2fa_required' and 'sender_verification_legacy' are attached by SendGrid itself ('sender_verification_legacy' on some accounts only). They are kept in state only when the configuration lists them, so there is no need to list them, and configurations that do still converge.

'sender_verification_eligible' is added whenever the provider sends scopes: on create and on an update that changes scopes, whether or not it is configured. A rename alone does not send scopes, and SendGrid keeps the key's permissions. The scope is kept in state only when the configuration declares it, so both styles converge.`,

		CreateContext: resourceSendgridAPIKeyCreate,
		ReadContext:   resourceSendgridAPIKeyRead,
		UpdateContext: resourceSendgridAPIKeyUpdate,
		DeleteContext: resourceSendgridAPIKeyDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:         schema.TypeString,
				Description:  "The name you will use to describe this API Key.",
				Required:     true,
				ValidateFunc: validation.StringLenBetween(1, maxStringLength),
			},
			"scopes": {
				Type:        schema.TypeSet,
				Description: "The individual permissions that you are giving to this API Key.",
				Optional:    true,
				Computed:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
			},
			"api_key": {
				Type:        schema.TypeString,
				Description: "The API key created by the API.",
				Computed:    true,
				Sensitive:   true,
			},
			"sub_user_on_behalf_of": {
				Type:        schema.TypeString,
				Description: "The subuser's username. The API call is made on behalf of the subuser account.",
				Optional:    true,
			},
		},
	}
}

// sendgridAPIKeyAutomaticScopes are scopes SendGrid attaches to every API key
// on its own. They cannot be assigned or removed through the API and come back
// on every read, so keeping them in state when the configuration does not list
// them would re-plan their removal forever. A configuration that lists them,
// as one written around the old drift does, keeps them.
var sendgridAPIKeyAutomaticScopes = map[string]bool{
	"2fa_exempt":                 true,
	"2fa_required":               true,
	"sender_verification_legacy": true,
}

// senderVerificationEligibleScope is appended to every write by this provider.
// It is kept in state only when the prior state (the configuration, right
// after a create or update) already has it, so configs with and without it
// both converge. An imported key therefore starts without it.
const senderVerificationEligibleScope = "sender_verification_eligible"

func scopeInScopes(scopes []string, scope string) bool {
	for _, v := range scopes {
		if v == scope {
			return true
		}
	}

	return false
}

// apiKeyWriteScopes returns the configured scopes to send to SendGrid, with
// sender_verification_eligible added when it is not already present. Scopes
// are sent on create and on an update that changes them; a rename alone sends
// none, and SendGrid keeps the key's permissions.
func apiKeyWriteScopes(set *schema.Set) []string {
	var scopes []string
	for _, scope := range set.List() {
		scopes = append(scopes, scope.(string))
	}

	if ok := scopeInScopes(scopes, senderVerificationEligibleScope); !ok {
		scopes = append(scopes, senderVerificationEligibleScope)
	}

	return scopes
}

// apiKeyStateScopes filters the scopes SendGrid returned down to the ones the
// configuration declares: automatic scopes and sender_verification_eligible
// are kept only when the prior state (the configuration, right after a create
// or update) had them.
func apiKeyStateScopes(apiScopes []string, prior *schema.Set) []string {
	keepEligible := prior.Contains(senderVerificationEligibleScope)

	scopes := []string{}
	for _, scope := range apiScopes {
		if sendgridAPIKeyAutomaticScopes[scope] && !prior.Contains(scope) {
			continue
		}
		if scope == senderVerificationEligibleScope && !keepEligible {
			continue
		}
		scopes = append(scopes, scope)
	}

	return scopes
}

func resourceSendgridAPIKeyCreate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	name := d.Get("name").(string)
	onBehalfOf := d.Get("sub_user_on_behalf_of").(string)

	c := config.NewClient(onBehalfOf)

	scopes := apiKeyWriteScopes(d.Get("scopes").(*schema.Set))

	apiKeyStruct, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.CreateAPIKey(ctx, name, scopes)
	})

	apiKey := apiKeyStruct.(*sendgrid.APIKey)

	if err != nil {
		return diag.FromErr(err)
	}

	d.SetId(apiKey.ID)
	//nolint:errcheck
	d.Set("api_key", apiKey.APIKey)

	return resourceSendgridAPIKeyRead(ctx, d, m)
}

func resourceSendgridAPIKeyRead(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	onBehalfOf := d.Get("sub_user_on_behalf_of").(string)

	c := config.NewClient(onBehalfOf)

	apiKey, err := c.ReadAPIKey(ctx, d.Id())
	if err.Err != nil {
		if err.StatusCode == http.StatusNotFound {
			d.SetId("")
			return nil
		}

		return diag.FromErr(err.Err)
	}

	//nolint:errcheck
	d.Set("name", apiKey.Name)
	//nolint:errcheck
	d.Set("scopes", apiKeyStateScopes(apiKey.Scopes, d.Get("scopes").(*schema.Set)))

	return nil
}

func resourceSendgridAPIKeyUpdate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	onBehalfOf := d.Get("sub_user_on_behalf_of").(string)

	c := config.NewClient(onBehalfOf)

	a := sendgrid.APIKey{
		ID:   d.Id(),
		Name: d.Get("name").(string),
	}

	if d.HasChange("scopes") {
		a.Scopes = apiKeyWriteScopes(d.Get("scopes").(*schema.Set))
	}

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.UpdateAPIKey(ctx, d.Id(), a.Name, a.Scopes)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return resourceSendgridAPIKeyRead(ctx, d, m)
}

func resourceSendgridAPIKeyDelete(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	onBehalfOf := d.Get("sub_user_on_behalf_of").(string)

	c := config.NewClient(onBehalfOf)

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.DeleteAPIKey(ctx, d.Id())
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}
