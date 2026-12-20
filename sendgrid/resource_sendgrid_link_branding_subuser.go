/*
Provide a resource to associate a parent account's link branding with a subuser.
Example Usage
```hcl

	resource "sendgrid_link_branding_subuser" "team" {
		link_id  = sendgrid_link_branding.main.id
		username = sendgrid_subuser.team.username
	}

```
Import
A link branding subuser association can be imported by `linkId/username` or by `username`, e.g.
```hcl
$ terraform import sendgrid_link_branding_subuser.team 12345/team-a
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

// linkBrandingIDPattern is how SendGrid writes a link branding ID. The provider
// compares IDs as strings, so "0123" must not pass for "123".
var linkBrandingIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

var (
	errLinkBrandingNotValidated = errors.New("it is not validated")
	errLinkBrandingNotAssigned  = errors.New(
		"SendGrid does not report the link branding as assigned after the request to assign it")
	errLinkBrandingUnconfirmed = errors.New("the assignment cannot be confirmed")
)

// https://www.twilio.com/docs/sendgrid/api-reference/link-branding/associate-a-branded-link-with-a-subuser
func resourceSendgridLinkBrandingSubuser() *schema.Resource {
	return &schema.Resource{
		Description: "Assigns a link branding of the parent account to a subuser, so the subuser's tracked links " +
			"use the parent's branded domain without new DNS records.\n\n" +
			"A subuser holds one assigned link branding, so assigning one takes away the one the subuser has, " +
			"whether through a changed `link_id` or on creation. The provider first checks that the new " +
			"link branding exists and is validated, and puts the previous one back if SendGrid still refuses " +
			"the new one or accepts the request without assigning it.\n\n" +
			"When another link branding is assigned to the subuser outside Terraform, the association this " +
			"resource manages no longer exists. The provider then removes the resource from state with a warning: " +
			"the next apply assigns the configured link branding again, " +
			"and destroying the resource leaves the other link branding in place.",

		CreateContext: resourceSendgridLinkBrandingSubuserCreate,
		ReadContext:   resourceSendgridLinkBrandingSubuserRead,
		UpdateContext: resourceSendgridLinkBrandingSubuserUpdate,
		DeleteContext: resourceSendgridLinkBrandingSubuserDelete,
		Importer: &schema.ResourceImporter{
			StateContext: resourceSendgridLinkBrandingSubuserImport,
		},

		Schema: map[string]*schema.Schema{
			"link_id": {
				Type: schema.TypeString,
				Description: "ID of the parent account's link branding to assign to the subuser. " +
					"It must be validated first. Changing it assigns the new link branding in place.",
				Required: true,
				ValidateFunc: validation.StringMatch(linkBrandingIDPattern,
					"must be a link branding ID: a positive number without leading zeros"),
			},
			"username": {
				Type:         schema.TypeString,
				Description:  "Username of the subuser the link branding is assigned to.",
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.StringIsNotEmpty,
			},
			"domain": {
				Type:        schema.TypeString,
				Description: "Domain of the assigned link branding.",
				Computed:    true,
			},
			"subdomain": {
				Type:        schema.TypeString,
				Description: "Subdomain of the assigned link branding.",
				Computed:    true,
			},
			"valid": {
				Type:        schema.TypeBool,
				Description: "Indicates if the assigned link branding is valid.",
				Computed:    true,
			},
		},
	}
}

// linkBrandingID is the ID of a link branding as the provider keeps it, or ""
// for the link with no ID that stands for "none assigned".
func linkBrandingID(link *sendgrid.LinkBranding) string {
	if link == nil || link.ID == 0 {
		return ""
	}

	return fmt.Sprint(link.ID)
}

// lookupSubuserLinkBranding returns the link branding assigned to the subuser.
// A link with no ID means none is assigned, which a 404 says as well.
func lookupSubuserLinkBranding(
	ctx context.Context,
	c *sendgrid.Client,
	username string,
) (*sendgrid.LinkBranding, sendgrid.RequestError) {
	link, err := c.ReadLinkBrandingSubuser(ctx, username)
	if err.Err != nil && err.StatusCode == http.StatusNotFound {
		return &sendgrid.LinkBranding{}, sendgrid.RequestError{StatusCode: http.StatusOK, Err: nil}
	}

	return link, err
}

// readSubuserLinkBranding is lookupSubuserLinkBranding with a rate-limited
// request retried. Every operation of the resource reads through it.
func readSubuserLinkBranding(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
) (*sendgrid.LinkBranding, error) {
	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return lookupSubuserLinkBranding(ctx, c, username)
	})
	if err != nil {
		return nil, err
	}

	if link, ok := resp.(*sendgrid.LinkBranding); ok && link != nil {
		return link, nil
	}

	return &sendgrid.LinkBranding{}, nil
}

// disassociateSubuserLinkBranding takes the link branding away from the subuser
// if it is still linkID. SendGrid removes an association by username alone,
// whichever link is assigned, so every attempt reads the assignment again
// first: a retry after a rate limit must not remove a link assigned meanwhile.
// The gap between that read and the removal cannot be closed.
func disassociateSubuserLinkBranding(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
	linkID string,
) error {
	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		link, readErr := lookupSubuserLinkBranding(ctx, c, username)
		if readErr.Err != nil {
			return false, readErr
		}

		if linkBrandingID(link) != linkID {
			return false, sendgrid.RequestError{StatusCode: http.StatusOK, Err: nil}
		}

		return c.DisassociateLinkBrandingSubuser(ctx, username)
	})

	return err
}

// checkLinkBrandingAssignable tells whether SendGrid can be expected to accept
// the link branding for a subuser: it has to exist and to be validated.
func checkLinkBrandingAssignable(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	linkID string,
) error {
	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.ReadLinkBranding(ctx, linkID)
	})
	if err != nil {
		return err
	}

	if link, ok := resp.(*sendgrid.LinkBranding); !ok || link == nil || !link.Valid {
		return errLinkBrandingNotValidated
	}

	return nil
}

// assignSubuserLinkBranding makes linkID the subuser's link branding.
//
// A subuser holds one, and SendGrid does not document whether assigning a link
// replaces the one already there, so that one is taken away first. The subuser
// must not end up without a working link branding because of it: the new link
// is checked before anything is removed, and the previous one is put back when
// the assignment fails after all. A request SendGrid accepts without assigning
// the link is such a failure, so the assignment is read back here, while the
// previous link is still known.
func assignSubuserLinkBranding(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	linkID string,
	username string,
) error {
	// Nothing is changed while the current assignment is unknown.
	current, err := readSubuserLinkBranding(ctx, d, c, username)
	if err != nil {
		return err
	}

	previous := linkBrandingID(current)
	if previous == linkID {
		return nil
	}

	if previous != "" {
		if err := checkLinkBrandingAssignable(ctx, d, c, linkID); err != nil {
			return fmt.Errorf("link branding %s cannot replace link branding %s of subuser %q, which is kept: %w",
				linkID, previous, username, err)
		}

		if err := disassociateSubuserLinkBranding(ctx, d, c, username, previous); err != nil {
			return err
		}
	}

	_, err = sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.AssociateLinkBrandingSubuser(ctx, linkID, username)
	})
	if err == nil {
		err = confirmSubuserLinkBranding(ctx, d, c, linkID, username)
	}

	// Only a link known not to be assigned is a reason to put the previous one
	// back. confirmSubuserLinkBranding says so with errLinkBrandingNotAssigned;
	// a refused request leaves the subuser without a link as well.
	if err == nil || previous == "" || errors.Is(err, errLinkBrandingUnconfirmed) {
		return err
	}

	return restoreSubuserLinkBranding(ctx, d, c, username, previous, err)
}

// confirmSubuserLinkBranding reads the assignment back after SendGrid accepted
// the request for linkID. It returns errLinkBrandingNotAssigned when the subuser
// has no link branding, and an error marked errLinkBrandingUnconfirmed when the
// assignment cannot be read or another link branding is assigned: nothing must
// be put back over a link that is, or may be, assigned.
func confirmSubuserLinkBranding(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	linkID string,
	username string,
) error {
	current, err := readSubuserLinkBranding(ctx, d, c, username)
	if err != nil {
		return fmt.Errorf("%w: SendGrid accepted link branding %s for subuser %q, but the assignment cannot be read: %w",
			errLinkBrandingUnconfirmed, linkID, username, err)
	}

	switch linkBrandingID(current) {
	case linkID:
		return nil
	case "":
		return fmt.Errorf("%w: link branding %s for subuser %q", errLinkBrandingNotAssigned, linkID, username)
	default:
		return fmt.Errorf("%w: SendGrid accepted link branding %s for subuser %q, which has link branding %s now",
			errLinkBrandingUnconfirmed, linkID, username, linkBrandingID(current))
	}
}

// restoreSubuserLinkBranding puts the previous link branding back after the new
// one could not be assigned, and reports the failure either way. It leaves the
// subuser alone when a link branding is assigned by now, or when that cannot be
// told.
func restoreSubuserLinkBranding(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
	previous string,
	cause error,
) error {
	current, err := readSubuserLinkBranding(ctx, d, c, username)
	if err == nil && current.ID != 0 {
		return fmt.Errorf("the new link branding could not be assigned to subuser %q, which has link branding %s now: %w",
			username, linkBrandingID(current), cause)
	}

	if err == nil {
		_, err = sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
			return c.AssociateLinkBrandingSubuser(ctx, previous, username)
		})
	}

	if err != nil {
		return fmt.Errorf("the new link branding could not be assigned to subuser %q, and link branding %s could not "+
			"be put back (%w), so the subuser may be left without a link branding: %w", username, previous, err, cause)
	}

	return fmt.Errorf("the new link branding could not be assigned to subuser %q, and link branding %s was put back: %w",
		username, previous, cause)
}

// readAssignedSubuserLinkBranding refreshes state after an assignment and fails
// when SendGrid does not report the wanted link as assigned.
func readAssignedSubuserLinkBranding(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	diags := resourceSendgridLinkBrandingSubuserRead(ctx, d, m)
	if !diags.HasError() && d.Id() == "" {
		return diag.FromErr(fmt.Errorf("%w: link branding %s for subuser %q",
			errLinkBrandingNotAssigned, linkID, username))
	}

	return diags
}

func resourceSendgridLinkBrandingSubuserCreate(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	if err := assignSubuserLinkBranding(ctx, d, c, linkID, username); err != nil {
		return diag.FromErr(err)
	}

	// SendGrid keeps one link branding per subuser and addresses it by username.
	d.SetId(username)

	return readAssignedSubuserLinkBranding(ctx, d, m)
}

func resourceSendgridLinkBrandingSubuserRead(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	username := d.Id()
	// Until it is refreshed below, link_id holds the link this resource
	// assigned, or the one an import named. It is empty for an import by username.
	owned := d.Get("link_id").(string)

	link, err := readSubuserLinkBranding(ctx, d, c, username)
	if err != nil {
		return diag.FromErr(err)
	}

	linkID := linkBrandingID(link)
	if linkID == "" {
		d.SetId("")
		return nil
	}

	// Another link is assigned, so the association this resource manages is gone.
	// Kept in state, it would make a destroy take away a link that this resource
	// does not own: SendGrid removes an association by username alone.
	if owned != "" && owned != linkID {
		d.SetId("")

		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "Link branding assigned outside Terraform",
			Detail: fmt.Sprintf(
				"Subuser %q now has link branding %s, not link branding %s that this resource assigned. "+
					"The resource is removed from state, so destroying it leaves link branding %s in place. "+
					"Applying the configuration assigns the configured link branding instead.",
				username, linkID, owned, linkID),
		}}
	}

	//nolint:errcheck
	d.Set("link_id", linkID)
	//nolint:errcheck
	d.Set("username", username)
	//nolint:errcheck
	d.Set("domain", link.Domain)
	//nolint:errcheck
	d.Set("subdomain", link.Subdomain)
	//nolint:errcheck
	d.Set("valid", link.Valid)

	return nil
}

// Only link_id changes in place: the subuser gets the new link branding instead
// of the previous one, which a replacement would remove before the new one is
// known to be assignable.
func resourceSendgridLinkBrandingSubuserUpdate(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	if err := assignSubuserLinkBranding(ctx, d, c, linkID, username); err != nil {
		// Keep the previous link_id in state: the SDK would record the new one,
		// which is not assigned.
		d.Partial(true)

		return diag.FromErr(err)
	}

	return readAssignedSubuserLinkBranding(ctx, d, m)
}

func resourceSendgridLinkBrandingSubuserDelete(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	// State holds the link this resource assigned: Read drops the resource when
	// the subuser has another one. A subuser reassigned since the last refresh
	// keeps the link this resource does not own.
	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	return diag.FromErr(disassociateSubuserLinkBranding(ctx, d, c, username, linkID))
}

// An import by "linkID/username" names the link branding the subuser is expected
// to have, and fails when it has another one. The bare username takes whichever
// is assigned.
func resourceSendgridLinkBrandingSubuserImport(
	_ context.Context,
	d *schema.ResourceData,
	_ interface{},
) ([]*schema.ResourceData, error) {
	if linkID, username, found := strings.Cut(d.Id(), "/"); found && linkBrandingIDPattern.MatchString(linkID) {
		d.SetId(username)

		if err := d.Set("link_id", linkID); err != nil {
			return nil, err
		}
	}

	return []*schema.ResourceData{d}, nil
}
