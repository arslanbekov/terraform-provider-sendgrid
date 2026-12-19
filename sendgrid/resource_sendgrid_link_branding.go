/*
Provide a resource to manage link branding.
Example Usage
```hcl

	resource "sendgrid_link_branding" "default" {
		domain = "example.com"
	    is_default = true
	}

```
Import
An unsubscribe group can be imported, e.g.
```hcl
$ terraform import sendgrid_link_branding.default linkId
```
*/
package sendgrid

import (
	"context"
	"fmt"
	"net/http"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

func resourceSendgridLinkBranding() *schema.Resource { //nolint:funlen
	return &schema.Resource{
		Description: "Manages link branding (formerly link whitelabel): the branded domain SendGrid uses " +
			"for click-tracked links and open tracking.\n\n" +
			"`auto_ssl` and `region` can only be set when the link branding is created. " +
			"Changing either one in the configuration replaces the link branding.\n\n" +
			"With `auto_ssl`, `dns` holds four records instead of two. Publish all of them before validation. " +
			"`auto_ssl_available` turns true once the certificate is issued and live.\n\n" +
			"`region` is not compared for a link branding that already exists and has no region in state: " +
			"one that was imported, or created by an earlier provider version. " +
			"Adding `region` to its configuration changes nothing. " +
			"To move it to another region, replace it with `terraform apply -replace`.\n\n" +
			"`us` and `global` are the same region.",

		CreateContext: resourceSendgridLinkBrandingCreate,
		ReadContext:   resourceSendgridLinkBrandingRead,
		UpdateContext: resourceSendgridLinkBrandingUpdate,
		DeleteContext: resourceSendgridLinkBrandingDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"domain": {
				Type:        schema.TypeString,
				Description: "Domain being authenticated.",
				Required:    true,
				ForceNew:    true,
			},
			"subdomain": {
				Type:        schema.TypeString,
				Description: "The subdomain to use for this link branding.",
				Optional:    true,
				Computed:    true,
				ForceNew:    true,
			},
			"username": {
				Type:        schema.TypeString,
				Description: "The username associated with this domain.",
				Computed:    true,
			},
			"is_default": {
				Type:        schema.TypeBool,
				Description: "Indicates if this is the default link branding.",
				Optional:    true,
			},
			"valid": {
				Type: schema.TypeBool,
				Description: "Indicates if this is a valid link branding or not. " +
					"Set to `true` to attempt validation on first update.",
				Optional: true,
				Computed: true,
			},
			"region": {
				Type: schema.TypeString,
				Description: "The region of the link branding: `global` (the default on the SendGrid side, " +
					"also accepted as `us`) or `eu`. Cannot be changed after creation. " +
					"For a link branding that already exists and whose region is not in state " +
					"(imported, or created by an earlier provider version) the argument is not compared, " +
					"so adding it never replaces the link branding; use `terraform apply -replace` to move one.",
				Optional:         true,
				Computed:         true,
				ForceNew:         true,
				ValidateFunc:     validation.StringInSlice([]string{regionGlobal, regionUS, regionEU}, false),
				DiffSuppressFunc: suppressRegionDiff,
			},
			"auto_ssl": {
				Type: schema.TypeBool,
				Description: "Have SendGrid provision and renew the SSL certificate of the branded link, " +
					"so that tracked links are served over HTTPS. Adds two records to `dns`, " +
					"which must be published with the others before validation. " +
					"Cannot be changed after creation: changing it replaces the link branding.",
				Optional:         true,
				Computed:         true,
				ForceNew:         true,
				DiffSuppressFunc: suppressAutoSSLOffDiff,
			},
			"auto_ssl_available": {
				Type:        schema.TypeBool,
				Description: "Indicates if the certificate requested with `auto_ssl` is issued and live.",
				Computed:    true,
			},
			"dns": {
				Type: schema.TypeList,
				Description: "The DNS records to publish for the link branding. With `auto_ssl`, the list also " +
					"holds the CNAME and TXT records SendGrid needs to issue and renew the certificate.",
				Computed: true,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"valid": {
							Type:        schema.TypeBool,
							Description: "Indicates if this DNS record is valid.",
							Computed:    true,
						},
						"type": {
							Type:        schema.TypeString,
							Description: "The type of DNS record.",
							Computed:    true,
						},
						"host": {
							Type:        schema.TypeString,
							Description: "The host that this DNS record is created for.",
							Computed:    true,
						},
						"data": {
							Type:        schema.TypeString,
							Description: "The actual DNS record.",
							Computed:    true,
						},
					},
				},
			},
		},
	}
}

// suppressAutoSSLOffDiff keeps an existing link branding that has no auto_ssl in
// state when the configuration sets auto_ssl to false. Read fills auto_ssl in
// when SendGrid reports it or returns the certificate records, so a link left
// without it has auto_ssl off as far as the provider can tell: there is
// nothing to change, and a diff here would replace a working link branding.
func suppressAutoSSLOffDiff(_, oldValue, newValue string, d *schema.ResourceData) bool {
	return oldValue == "" && newValue == "false" && d.Id() != ""
}

// hasDNSRecord tells a record SendGrid returned from an absent or empty one.
func hasDNSRecord(record *sendgrid.LinkBrandingDNSValue) bool {
	return record != nil && record.Type != ""
}

func resourceSendgridLinkBrandingCreate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	domain := d.Get("domain").(string)
	subdomain := d.Get("subdomain").(string)
	isDefault := d.Get("is_default").(bool)
	region := d.Get("region").(string)
	autoSSL := d.Get("auto_ssl").(bool)

	apiKeyStruct, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.CreateLinkBranding(ctx, domain, subdomain, isDefault, region, autoSSL)
	})

	link := apiKeyStruct.(*sendgrid.LinkBranding)

	if err != nil {
		return diag.FromErr(err)
	}

	d.SetId(fmt.Sprint(link.ID))

	return resourceSendgridLinkBrandingRead(ctx, d, m)
}

func resourceSendgridLinkBrandingRead(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	link, err := c.ReadLinkBranding(ctx, d.Id())
	if err.Err != nil {
		if err.StatusCode == http.StatusNotFound {
			d.SetId("")
			return nil
		}
		return diag.FromErr(err.Err)
	}

	//nolint:errcheck
	d.Set("domain", link.Domain)
	//nolint:errcheck
	d.Set("subdomain", link.Subdomain)
	//nolint:errcheck
	d.Set("username", link.Username)
	//nolint:errcheck
	d.Set("is_default", link.IsDefault)
	//nolint:errcheck
	d.Set("valid", link.Valid)
	//nolint:errcheck
	d.Set("auto_ssl_available", link.IsAutoSSLAvailable())

	// region and auto_ssl are fixed at creation and force a replacement, so
	// state only takes what SendGrid actually reports. A response without
	// them leaves state alone: writing a guess would plan a replacement of a
	// working link branding.
	if link.Region != "" {
		//nolint:errcheck
		d.Set("region", link.Region)
	}

	switch {
	case link.AutoSSL != nil:
		//nolint:errcheck
		d.Set("auto_ssl", *link.AutoSSL)
	case hasDNSRecord(link.DNS.ACMEChallengeCNAME) || hasDNSRecord(link.DNS.CFCustomHostnameTXT):
		// The certificate records exist only for a link created with auto_ssl.
		//nolint:errcheck
		d.Set("auto_ssl", true)
	}

	records := []*sendgrid.LinkBrandingDNSValue{
		&link.DNS.DomainCNAME,
		&link.DNS.OwnerCNAME,
		link.DNS.ACMEChallengeCNAME,
		link.DNS.CFCustomHostnameTXT,
	}

	dns := make([]interface{}, 0, len(records))

	for _, record := range records {
		if !hasDNSRecord(record) {
			continue
		}

		dns = append(dns, map[string]interface{}{
			"type":  record.Type,
			"valid": record.Valid,
			"host":  record.Host,
			"data":  record.Data,
		})
	}

	if er := d.Set("dns", dns); er != nil {
		return diag.FromErr(er)
	}

	return nil
}

func resourceSendgridLinkBrandingUpdate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	isDefault := d.Get("is_default").(bool)

	link, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.UpdateLinkBranding(ctx, d.Id(), isDefault)
	})
	if err != nil {
		return diag.FromErr(err)
	}

	if !link.(*sendgrid.LinkBranding).Valid && d.Get("valid").(bool) {
		if err := c.ValidateLinkBranding(ctx, d.Id()); err.Err != nil || err.StatusCode != 200 {
			if err.Err != nil {
				return diag.FromErr(err.Err)
			}

			return diag.Errorf("unable to validate link branding DNS configuration")
		}
	}

	return resourceSendgridLinkBrandingRead(ctx, d, m)
}

func resourceSendgridLinkBrandingDelete(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	config := m.(*Config)
	c := config.NewClient("")

	_, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.DeleteLinkBranding(ctx, d.Id())
	})
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}
