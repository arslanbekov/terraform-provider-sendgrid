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
A domain authentication subuser association can be imported by `domainId/username`, or by `username`
when the subuser has exactly one domain, e.g.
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

// maxSubuserDomainAuthentications is how many authenticated domains SendGrid
// lets a subuser hold.
const maxSubuserDomainAuthentications = 5

// domainAuthenticationIDPattern is how SendGrid writes an authenticated domain
// ID. The provider compares IDs as strings, so "0123" must not pass for "123".
var domainAuthenticationIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

var (
	errDomainAuthenticationNotAssigned = errors.New(
		"SendGrid does not report the authenticated domain as assigned after the request to assign it")
	errNoDomainAuthenticationAssigned = errors.New("no authenticated domain is assigned to the subuser")
	errSeveralDomainAuthentications   = errors.New(
		"the subuser has several authenticated domains: name the one to import as domainID/username")
)

// https://www.twilio.com/docs/sendgrid/api-reference/domain-authentication/associate-an-authenticated-domain-with-a-subuser-multiple
func resourceSendgridDomainAuthenticationSubuser() *schema.Resource {
	return &schema.Resource{
		Description: "Assigns an authenticated domain of the parent account to a subuser, so the subuser " +
			"sends from the parent's validated domain without new DNS records.\n\n" +
			"A subuser can hold up to five domains. Each resource manages one of them and leaves the others " +
			"alone, so several resources can assign several domains to one subuser.\n\n" +
			"The domain must be validated before it can be assigned. Changing `domain_id` assigns the new " +
			"domain first and removes the previous one after that, so the subuser keeps an authenticated " +
			"domain when SendGrid refuses the new one. A subuser that already holds five domains has no room " +
			"for the new one: remove one first.\n\n" +
			"When the domain is no longer assigned to the subuser, the provider removes the resource from " +
			"state, and the next apply assigns the domain again.",

		CreateContext: resourceSendgridDomainAuthenticationSubuserCreate,
		ReadContext:   resourceSendgridDomainAuthenticationSubuserRead,
		UpdateContext: resourceSendgridDomainAuthenticationSubuserUpdate,
		DeleteContext: resourceSendgridDomainAuthenticationSubuserDelete,
		Importer: &schema.ResourceImporter{
			StateContext: resourceSendgridDomainAuthenticationSubuserImport,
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

// splitDomainAuthenticationSubuserID splits the "domainID/username" ID, where
// domainID is the domain this resource assigned. A bare username leaves the
// domain ID empty.
func splitDomainAuthenticationSubuserID(id string) (string, string) {
	if idx := strings.LastIndex(id, "/"); idx >= 0 {
		return id[:idx], id[idx+1:]
	}

	return "", id
}

// domainAuthenticationID is the ID of an authenticated domain as the provider
// keeps it, or "" for the domain with no ID that stands for "none assigned".
func domainAuthenticationID(auth *sendgrid.DomainAuthentication) string {
	if auth == nil || auth.ID == 0 {
		return ""
	}

	return fmt.Sprint(auth.ID)
}

func findDomainAuthentication(auths []sendgrid.DomainAuthentication, domainID string) *sendgrid.DomainAuthentication {
	for i := range auths {
		if domainAuthenticationID(&auths[i]) == domainID {
			return &auths[i]
		}
	}

	return nil
}

// listSubuserDomainAuthentications returns the authenticated domains SendGrid
// lists for the subuser. A 404 is an empty list; any other failure is an error,
// never an empty list. A rate-limited request is retried.
func listSubuserDomainAuthentications(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
) ([]sendgrid.DomainAuthentication, error) {
	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		auths, readErr := c.ReadDomainAuthenticationsSubuser(ctx, username)
		if readErr.Err != nil && readErr.StatusCode == http.StatusNotFound {
			return []sendgrid.DomainAuthentication{}, sendgrid.RequestError{StatusCode: http.StatusOK, Err: nil}
		}

		return auths, readErr
	})
	if err != nil {
		return nil, err
	}

	auths, _ := resp.([]sendgrid.DomainAuthentication)

	return auths, nil
}

// readSubuserDomainAuthentication returns the domain SendGrid's single-domain
// lookup gives for the subuser. A domain with no ID means none, which a 404
// says as well. A rate-limited request is retried.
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

// subuserDomainAuthentications returns every domain assigned to the subuser.
//
// That is the list SendGrid keeps for up to five domains, plus the domain its
// single-domain lookup returns when the list does not have it. Earlier provider
// versions assigned through the single-domain request, and SendGrid does not
// say whether such an assignment shows in the list.
func subuserDomainAuthentications(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
) ([]sendgrid.DomainAuthentication, error) {
	auths, err := listSubuserDomainAuthentications(ctx, d, c, username)
	if err != nil {
		return nil, err
	}

	single, err := readSubuserDomainAuthentication(ctx, d, c, username)
	if err != nil {
		return nil, err
	}

	if id := domainAuthenticationID(single); id != "" && findDomainAuthentication(auths, id) == nil {
		auths = append(auths, *single)
	}

	return auths, nil
}

// heldDomainAuthentication returns the subuser's domain with the given ID, or
// nil when the subuser does not hold it. The answer is nil only after SendGrid
// was read successfully: an error must not pass for an absent domain.
func heldDomainAuthentication(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
	domainID string,
) (*sendgrid.DomainAuthentication, error) {
	auths, err := listSubuserDomainAuthentications(ctx, d, c, username)
	if err != nil {
		return nil, err
	}

	if auth := findDomainAuthentication(auths, domainID); auth != nil {
		return auth, nil
	}

	// Not in the list: see subuserDomainAuthentications for the second read.
	single, err := readSubuserDomainAuthentication(ctx, d, c, username)
	if err != nil {
		return nil, err
	}

	if domainAuthenticationID(single) == domainID {
		return single, nil
	}

	return nil, nil
}

// assignSubuserDomainAuthentication makes the domain one of the subuser's. It
// sends nothing when the subuser holds the domain already, and it never takes
// another domain away: SendGrid's request for adding a domain keeps the others.
func assignSubuserDomainAuthentication(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	domainID string,
	username string,
) error {
	// Nothing is sent while the list of the subuser's domains cannot be read.
	auths, err := listSubuserDomainAuthentications(ctx, d, c, username)
	if err != nil {
		return err
	}

	if findDomainAuthentication(auths, domainID) != nil {
		return nil
	}

	// A domain assigned by an earlier provider version may be missing from the
	// list: see subuserDomainAuthentications. This read only spares a request,
	// so its failure does not stop the assignment. The request adds a domain and
	// removes none, and SendGrid does not document what the lookup answers for a
	// subuser with no domain: failing here could block every first assignment.
	if single, readErr := readSubuserDomainAuthentication(ctx, d, c, username); readErr == nil &&
		domainAuthenticationID(single) == domainID {
		return nil
	}

	_, err = sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.AddDomainAuthenticationSubuser(ctx, domainID, username)
	})
	if err == nil {
		return nil
	}

	// Say so when the reason is plain: the subuser has no room for another domain.
	if len(auths) >= maxSubuserDomainAuthentications {
		return fmt.Errorf("subuser %q already has %d authenticated domains and SendGrid allows up to %d, so remove "+
			"one before assigning domain %s; a change of domain_id removes the previous domain only after the "+
			"new one is assigned: %w", username, len(auths), maxSubuserDomainAuthentications, domainID, err)
	}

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
		return diag.FromErr(fmt.Errorf("%w: domain %s for subuser %q",
			errDomainAuthenticationNotAssigned, domainID, username))
	}

	return diags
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

	if err := assignSubuserDomainAuthentication(ctx, d, c, domainID, username); err != nil {
		return diag.FromErr(err)
	}

	d.SetId(domainID + "/" + username)

	return readAssignedSubuserDomainAuthentication(ctx, d, m)
}

func resourceSendgridDomainAuthenticationSubuserRead(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	// The ID names the domain this resource assigned. The resource exists for
	// as long as the subuser holds that domain, whatever other domains it has:
	// state never takes another domain's ID, which a destroy would then remove.
	owned, username := splitDomainAuthenticationSubuserID(d.Id())
	if owned == "" {
		owned = d.Get("domain_id").(string)
	}

	auth, err := heldDomainAuthentication(ctx, d, c, username, owned)
	if err != nil {
		return diag.FromErr(err)
	}

	if auth == nil {
		d.SetId("")
		return nil
	}

	d.SetId(owned + "/" + username)

	//nolint:errcheck
	d.Set("domain_id", owned)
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

	err := assignSubuserDomainAuthentication(ctx, d, c, domainID, username)
	if err == nil {
		// The previous domain goes only once the new one is known to be held.
		var held *sendgrid.DomainAuthentication

		held, err = heldDomainAuthentication(ctx, d, c, username, domainID)
		if err == nil && held == nil {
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
	// The request is scoped by domain ID, so it takes no other domain away.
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

// An import by "domainID/username" names the domain to take under management.
// A bare username works only for a subuser with exactly one domain: picking one
// of several would put a domain nobody chose under a resource that can remove it.
func resourceSendgridDomainAuthenticationSubuserImport(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) ([]*schema.ResourceData, error) {
	if strings.Contains(d.Id(), "/") {
		return []*schema.ResourceData{d}, nil
	}

	config := m.(*Config)
	c := config.NewClient("")
	username := d.Id()

	auths, err := subuserDomainAuthentications(ctx, d, c, username)
	if err != nil {
		return nil, err
	}

	switch len(auths) {
	case 0:
		return nil, fmt.Errorf("%w: %q", errNoDomainAuthenticationAssigned, username)
	case 1:
		d.SetId(domainAuthenticationID(&auths[0]) + "/" + username)

		return []*schema.ResourceData{d}, nil
	}

	ids := make([]string, 0, len(auths))
	for i := range auths {
		ids = append(ids, domainAuthenticationID(&auths[i])+"/"+username)
	}

	return nil, fmt.Errorf("%w: %s", errSeveralDomainAuthentications, strings.Join(ids, ", "))
}
