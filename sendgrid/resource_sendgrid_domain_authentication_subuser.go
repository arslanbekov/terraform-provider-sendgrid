/*
Provide a resource to associate a parent account's authenticated domain with a subuser.
Example Usage
```hcl

	resource "sendgrid_domain_authentication_subuser" "team" {
		domain_id = sendgrid_domain_authentication.main.id
		username  = sendgrid_subuser.team.username
	}

```
Import
A domain authentication subuser association can be imported by `domainId/username` or by `username`, e.g.
```hcl
$ terraform import sendgrid_domain_authentication_subuser.team 12345/team-a
```
*/
package sendgrid

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// https://www.twilio.com/docs/sendgrid/api-reference/domain-authentication/associate-an-authenticated-domain-with-a-subuser
func resourceSendgridDomainAuthenticationSubuser() *schema.Resource {
	return &schema.Resource{
		Description: "Assigns an authenticated domain of the parent account to a subuser, so the subuser " +
			"sends from the parent's validated domain without new DNS records.\n\n" +
			"The domain must be validated before it can be assigned, " +
			"and changing `domain_id` replaces the association.\n\n" +
			"When the subuser no longer holds this domain and has another one, assigned outside Terraform, " +
			"the association this resource manages no longer exists. The provider then removes the resource " +
			"from state with a warning: the next apply assigns the configured domain again, " +
			"and destroying the resource leaves the other domain in place.",

		CreateContext: resourceSendgridDomainAuthenticationSubuserCreate,
		ReadContext:   resourceSendgridDomainAuthenticationSubuserRead,
		DeleteContext: resourceSendgridDomainAuthenticationSubuserDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"domain_id": {
				Type:        schema.TypeString,
				Description: "ID of the parent account's authenticated domain to assign to the subuser.",
				Required:    true,
				ForceNew:    true,
			},
			"username": {
				Type:        schema.TypeString,
				Description: "Username of the subuser the domain is assigned to.",
				Required:    true,
				ForceNew:    true,
			},
			"domain": {
				Type:        schema.TypeString,
				Description: "Domain of the assigned authenticated domain.",
				Computed:    true,
			},
			"subdomain": {
				Type:        schema.TypeString,
				Description: "Subdomain of the assigned authenticated domain.",
				Computed:    true,
			},
			"valid": {
				Type:        schema.TypeBool,
				Description: "Indicates if the assigned authenticated domain is valid.",
				Computed:    true,
			},
		},
	}
}

func resourceSendgridDomainAuthenticationSubuserCreate(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	domainID := d.Get("domain_id").(string)
	username := d.Get("username").(string)

	// A domain that is assigned already is adopted as it is. The lookup is best
	// effort; the read below has the last word.
	assigned, readErr := c.ReadDomainAuthenticationSubuser(ctx, username)
	if readErr.Err != nil || fmt.Sprint(assigned.ID) != domainID {
		_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
			return c.AssociateDomainAuthenticationSubuser(ctx, domainID, username)
		})
		if err != nil {
			return diag.FromErr(err)
		}
	}

	d.SetId(domainID + "/" + username)

	diags := resourceSendgridDomainAuthenticationSubuserRead(ctx, d, m)
	if !diags.HasError() && d.Id() == "" {
		return diag.Errorf(
			"SendGrid does not report authenticated domain %s as assigned to subuser %q after the request to assign it",
			domainID, username)
	}

	return diags
}

// splitDomainAuthenticationSubuserID splits the "domainID/username" ID, where
// domainID is the domain this resource assigned. An import may pass the bare
// username, which leaves the domain ID empty.
func splitDomainAuthenticationSubuserID(id string) (string, string) {
	if idx := strings.LastIndex(id, "/"); idx >= 0 {
		return id[:idx], id[idx+1:]
	}

	return "", id
}

// heldDomainAuthentication returns the subuser's authenticated domain with the
// given ID, or nil when the subuser does not hold it or the list cannot be read.
func heldDomainAuthentication(
	ctx context.Context,
	c *sendgrid.Client,
	username string,
	domainID string,
) *sendgrid.DomainAuthentication {
	auths, err := c.ReadDomainAuthenticationsSubuser(ctx, username)
	if err.Err != nil {
		return nil
	}

	for i := range auths {
		if fmt.Sprint(auths[i].ID) == domainID {
			return &auths[i]
		}
	}

	return nil
}

func resourceSendgridDomainAuthenticationSubuserRead(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	owned, username := splitDomainAuthenticationSubuserID(d.Id())

	auth, err := c.ReadDomainAuthenticationSubuser(ctx, username)
	if err.Err != nil {
		if err.StatusCode == http.StatusNotFound {
			d.SetId("")
			return nil
		}

		return diag.FromErr(err.Err)
	}

	if auth.ID == 0 {
		d.SetId("")
		return nil
	}

	domainID := fmt.Sprint(auth.ID)

	if owned != "" && owned != domainID {
		// The lookup returns one domain and a subuser can hold several, so see
		// whether this resource's domain is still among them.
		held := heldDomainAuthentication(ctx, c, username, owned)
		if held == nil {
			// It is not: the association this resource manages is gone. Kept in
			// state under the other domain, it would make a destroy take away a
			// domain that this resource does not own.
			d.SetId("")

			return diag.Diagnostics{{
				Severity: diag.Warning,
				Summary:  "Authenticated domain assigned outside Terraform",
				Detail: fmt.Sprintf(
					"Subuser %q now has authenticated domain %s, not authenticated domain %s that this resource "+
						"assigned. The resource is removed from state, so destroying it leaves authenticated "+
						"domain %s in place. Applying the configuration assigns the configured domain again.",
					username, domainID, owned, domainID),
			}}
		}

		auth, domainID = held, owned
	}

	d.SetId(domainID + "/" + username)

	//nolint:errcheck
	d.Set("domain_id", domainID)
	//nolint:errcheck
	d.Set("username", username)
	//nolint:errcheck
	d.Set("domain", auth.Domain)
	//nolint:errcheck
	d.Set("subdomain", auth.Subdomain)
	//nolint:errcheck
	d.Set("valid", auth.Valid)

	return nil
}

func resourceSendgridDomainAuthenticationSubuserDelete(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	// The ID names the domain this resource assigned. State written by an earlier
	// version can hold another domain in domain_id, one assigned outside Terraform.
	domainID, _ := splitDomainAuthenticationSubuserID(d.Id())
	if domainID == "" {
		domainID = d.Get("domain_id").(string)
	}

	username := d.Get("username").(string)

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.DisassociateDomainAuthenticationSubuser(ctx, domainID, username)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}
