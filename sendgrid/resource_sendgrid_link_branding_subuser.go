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
	"fmt"
	"net/http"
	"strings"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// https://www.twilio.com/docs/sendgrid/api-reference/link-branding/associate-a-branded-link-with-a-subuser
func resourceSendgridLinkBrandingSubuser() *schema.Resource {
	return &schema.Resource{
		Description: "Assigns a link branding of the parent account to a subuser, so the subuser's tracked links " +
			"use the parent's branded domain without new DNS records.\n\n" +
			"The link branding must be validated before it can be assigned. " +
			"A subuser holds one assigned link branding: assigning one through this resource takes away " +
			"another link branding the subuser already has, and changing `link_id` replaces the association.\n\n" +
			"When another link branding is assigned to the subuser outside Terraform, the association this " +
			"resource manages no longer exists. The provider then removes the resource from state with a warning: " +
			"the next apply assigns the configured link branding again, " +
			"and destroying the resource leaves the other link branding in place.",

		CreateContext: resourceSendgridLinkBrandingSubuserCreate,
		ReadContext:   resourceSendgridLinkBrandingSubuserRead,
		DeleteContext: resourceSendgridLinkBrandingSubuserDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"link_id": {
				Type:        schema.TypeString,
				Description: "ID of the parent account's link branding to assign to the subuser. It must be validated first.",
				Required:    true,
				ForceNew:    true,
			},
			"username": {
				Type:        schema.TypeString,
				Description: "Username of the subuser the link branding is assigned to.",
				Required:    true,
				ForceNew:    true,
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

func resourceSendgridLinkBrandingSubuserCreate(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	// A subuser holds one link branding, and SendGrid does not document whether
	// assigning a link replaces the one already there. So look first: another
	// link is taken away, and the wanted one, when already assigned, is adopted
	// as it is. The lookup is best effort; the read below has the last word.
	assigned, _ := assignedLinkBrandingID(ctx, d, c, username)

	if assigned != "" && assigned != linkID {
		_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
			return c.DisassociateLinkBrandingSubuser(ctx, username)
		})
		if err != nil {
			return diag.FromErr(err)
		}
	}

	if assigned != linkID {
		_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
			return c.AssociateLinkBrandingSubuser(ctx, linkID, username)
		})
		if err != nil {
			return diag.FromErr(err)
		}
	}

	d.SetId(linkID + "/" + username)

	diags := resourceSendgridLinkBrandingSubuserRead(ctx, d, m)
	if !diags.HasError() && d.Id() == "" {
		return diag.Errorf(
			"SendGrid does not report link branding %s as assigned to subuser %q after the request to assign it",
			linkID, username)
	}

	return diags
}

// assignedLinkBrandingID returns the ID of the link branding assigned to the
// subuser, or "" when it has none. A rate-limited lookup is retried.
func assignedLinkBrandingID(
	ctx context.Context,
	d *schema.ResourceData,
	c *sendgrid.Client,
	username string,
) (string, error) {
	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		link, readErr := c.ReadLinkBrandingSubuser(ctx, username)
		if readErr.Err != nil && readErr.StatusCode == http.StatusNotFound {
			return &sendgrid.LinkBranding{}, sendgrid.RequestError{StatusCode: http.StatusOK, Err: nil}
		}

		return link, readErr
	})
	if err != nil {
		return "", err
	}

	if link, ok := resp.(*sendgrid.LinkBranding); ok && link != nil && link.ID != 0 {
		return fmt.Sprint(link.ID), nil
	}

	return "", nil
}

func resourceSendgridLinkBrandingSubuserRead(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	// The ID is "linkID/username", where linkID is the link this resource
	// assigned. An import may pass the bare username.
	owned, username := "", d.Id()
	if idx := strings.LastIndex(username, "/"); idx >= 0 {
		owned, username = username[:idx], username[idx+1:]
	}

	link, err := c.ReadLinkBrandingSubuser(ctx, username)
	if err.Err != nil {
		if err.StatusCode == http.StatusNotFound {
			d.SetId("")
			return nil
		}

		return diag.FromErr(err.Err)
	}

	if link.ID == 0 {
		d.SetId("")
		return nil
	}

	linkID := fmt.Sprint(link.ID)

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

	d.SetId(linkID + "/" + username)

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

func resourceSendgridLinkBrandingSubuserDelete(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	// State holds the link this resource assigned: Read drops the resource when
	// the subuser has another one.
	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	// SendGrid removes the association by username alone, whichever link is
	// assigned. Check that it is still this resource's link, so a subuser
	// reassigned since the last refresh keeps a link this resource does not own.
	assigned, err := assignedLinkBrandingID(ctx, d, c, username)
	if err != nil {
		return diag.FromErr(err)
	}

	if assigned != linkID {
		return nil
	}

	_, err = sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.DisassociateLinkBrandingSubuser(ctx, username)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}
