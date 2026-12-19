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
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// domainAuthenticationIDPattern is how SendGrid writes an authenticated domain
// ID. The provider compares IDs as strings, so "0123" must not pass for "123".
var domainAuthenticationIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

var errDomainAuthenticationNotAssigned = errors.New(
	"SendGrid does not report the authenticated domain as assigned after the request to assign it")

// https://www.twilio.com/docs/sendgrid/api-reference/domain-authentication/associate-an-authenticated-domain-with-a-subuser
func resourceSendgridDomainAuthenticationSubuser() *schema.Resource {
	return &schema.Resource{
		Description: "Assigns an authenticated domain of the parent account to a subuser, so the subuser " +
			"sends from the parent's validated domain without new DNS records.\n\n" +
			"The domain must be validated before it can be assigned. Changing `domain_id` assigns the new " +
			"domain first and removes the previous one after that, so the subuser keeps an authenticated " +
			"domain when SendGrid refuses the new one.\n\n" +
			"When the subuser no longer holds this domain and has another one, assigned outside Terraform, " +
			"the association this resource manages no longer exists. The provider then removes the resource " +
			"from state with a warning: the next apply assigns the configured domain again, " +
			"and destroying the resource leaves the other domain in place.",

		CreateContext: resourceSendgridDomainAuthenticationSubuserCreate,
		ReadContext:   resourceSendgridDomainAuthenticationSubuserRead,
		UpdateContext: resourceSendgridDomainAuthenticationSubuserUpdate,
		DeleteContext: resourceSendgridDomainAuthenticationSubuserDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"domain_id": {
				Type: schema.TypeString,
				Description: "ID of the parent account's authenticated domain to assign to the subuser. " +
					"Changing it assigns the new domain in place.",
				Required: true,
				ValidateFunc: validation.StringMatch(domainAuthenticationIDPattern,
					"must be an authenticated domain ID: a positive number without leading zeros"),
			},
			"username": {
				Type:         schema.TypeString,
				Description:  "Username of the subuser the domain is assigned to.",
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.StringIsNotEmpty,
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

	if err := associateSubuserDomainAuthentication(ctx, d, c, domainID, username); err != nil {
		return diag.FromErr(err)
	}

	d.SetId(domainID + "/" + username)

	return readAssignedSubuserDomainAuthentication(ctx, d, m)
}

// domainAuthenticationID is the ID of an authenticated domain as the provider
// keeps it, or "" for the domain with no ID that stands for "none assigned".
func domainAuthenticationID(auth *sendgrid.DomainAuthentication) string {
	if auth == nil || auth.ID == 0 {
		return ""
	}

	return fmt.Sprint(auth.ID)
}

// readSubuserDomainAuthentication returns the domain SendGrid's single-domain
// lookup gives for the subuser. A domain with no ID means none is assigned,
// which a 404 says as well. A rate-limited request is retried.
func readSubuserDomainAuthentication(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
) (*sendgrid.DomainAuthentication, error) {
	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		auth, readErr := c.ReadDomainAuthenticationSubuser(ctx, username)
		if readErr.Err != nil && readErr.StatusCode == http.StatusNotFound {
			return &sendgrid.DomainAuthentication{}, sendgrid.RequestError{StatusCode: http.StatusOK, Err: nil}
		}

		return auth, readErr
	})
	if err != nil {
		return nil, err
	}

	if auth, ok := resp.(*sendgrid.DomainAuthentication); ok && auth != nil {
		return auth, nil
	}

	return &sendgrid.DomainAuthentication{}, nil
}

// associateSubuserDomainAuthentication assigns the domain to the subuser. It
// takes no other domain away: what happens to one the subuser holds is up to
// SendGrid.
func associateSubuserDomainAuthentication(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	domainID string,
	username string,
) error {
	// A domain that is assigned already is adopted as it is. The lookup is best
	// effort: when it fails, the domain is assigned the way it was before this
	// lookup existed, which removes nothing.
	assigned, err := readSubuserDomainAuthentication(ctx, d, c, username)
	if err == nil && domainAuthenticationID(assigned) == domainID {
		return nil
	}

	_, err = sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.AssociateDomainAuthenticationSubuser(ctx, domainID, username)
	})

	return err
}

// readAssignedSubuserDomainAuthentication refreshes state after an assignment
// and fails when SendGrid does not report the wanted domain as assigned.
func readAssignedSubuserDomainAuthentication(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	domainID := d.Get("domain_id").(string)
	username := d.Get("username").(string)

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
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
	domainID string,
) *sendgrid.DomainAuthentication {
	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.ReadDomainAuthenticationsSubuser(ctx, username)
	})
	if err != nil {
		return nil
	}

	auths, _ := resp.([]sendgrid.DomainAuthentication)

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

	auth, err := readSubuserDomainAuthentication(ctx, d, c, username)
	if err != nil {
		return diag.FromErr(err)
	}

	domainID := domainAuthenticationID(auth)
	if domainID == "" {
		d.SetId("")
		return nil
	}

	if owned != "" && owned != domainID {
		// The lookup returns one domain and a subuser can hold several, so see
		// whether this resource's domain is still among them.
		held := heldDomainAuthentication(ctx, d, c, username, owned)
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

// Only domain_id changes in place. The new domain is assigned before the
// previous one is removed, so the subuser keeps an authenticated domain when
// SendGrid refuses the new one: a replacement would remove the previous domain
// first.
func resourceSendgridDomainAuthenticationSubuserUpdate(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	previous, _ := splitDomainAuthenticationSubuserID(d.Id())
	domainID := d.Get("domain_id").(string)
	username := d.Get("username").(string)

	err := associateSubuserDomainAuthentication(ctx, d, c, domainID, username)
	if err == nil {
		// The previous domain goes only once the new one is known to be held.
		var auth *sendgrid.DomainAuthentication

		auth, err = readSubuserDomainAuthentication(ctx, d, c, username)
		if err == nil && domainAuthenticationID(auth) != domainID &&
			heldDomainAuthentication(ctx, d, c, username, domainID) == nil {
			err = fmt.Errorf("%w: domain %s for subuser %q", errDomainAuthenticationNotAssigned, domainID, username)
		}
	}

	if err == nil && previous != "" && previous != domainID {
		_, err = sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
			return c.DisassociateDomainAuthenticationSubuser(ctx, previous, username)
		})
	}

	if err != nil {
		// Keep the previous domain_id in state: the SDK would record the new one.
		// If both domains are assigned by now, the next apply removes the previous one.
		d.Partial(true)

		return diag.FromErr(err)
	}

	d.SetId(domainID + "/" + username)

	return readAssignedSubuserDomainAuthentication(ctx, d, m)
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
