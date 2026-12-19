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
			"A subuser holds one assigned link branding through this resource, " +
			"and changing `link_id` replaces the association.\n\n" +
			"Destroying the resource removes only the association it manages. " +
			"SendGrid removes an association by subuser name alone, so the provider first checks " +
			"which link branding is assigned: one assigned to the subuser outside Terraform is left in place.",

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

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.AssociateLinkBrandingSubuser(ctx, linkID, username)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	d.SetId(linkID + "/" + username)

	return resourceSendgridLinkBrandingSubuserRead(ctx, d, m)
}

func resourceSendgridLinkBrandingSubuserRead(
	ctx context.Context,
	d *schema.ResourceData,
	m interface{},
) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	// The ID is "linkID/username"; an import may pass the bare username.
	username := d.Id()
	if idx := strings.LastIndex(username, "/"); idx >= 0 {
		username = username[idx+1:]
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
	if !strings.Contains(d.Id(), "/") {
		d.SetId(linkID + "/" + username)
	}

	// A link_id that differs from the configuration shows up in the plan as a
	// replacement, which disassociates the current link and assigns the wanted one.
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

	// link_id comes from state: after a drifted Read it is the link actually assigned.
	linkID := d.Get("link_id").(string)
	username := d.Get("username").(string)

	// SendGrid removes the association by username alone, whichever link is
	// assigned. Check first that it is still this resource's link, so a subuser
	// reassigned outside Terraform does not lose an association this resource
	// does not own.
	link, readErr := c.ReadLinkBrandingSubuser(ctx, username)
	if readErr.Err != nil {
		if readErr.StatusCode == http.StatusNotFound {
			return nil
		}

		return diag.FromErr(readErr.Err)
	}

	if link.ID == 0 || fmt.Sprint(link.ID) != linkID {
		return nil
	}

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.DisassociateLinkBrandingSubuser(ctx, username)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}
