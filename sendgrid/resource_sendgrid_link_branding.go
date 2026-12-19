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
	"strings"

	sendgrid "github.com/arslanbekov/terraform-provider-sendgrid/sdk"
	"github.com/hashicorp/terraform-plugin-log/tflog"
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
			"SendGrid does not report the region of a link branding, so one that was imported, or created " +
			"without `region`, has no region in state. The provider takes it to be in the default region: " +
			"`region = \"global\"` or `\"us\"` changes nothing for it, and `region = \"eu\"` plans a " +
			"replacement, because the provider cannot confirm that it is in the EU. For an imported " +
			"link branding that is in the EU already, leave `region` out or add " +
			"`lifecycle { ignore_changes = [region] }`.\n\n" +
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
					"also accepted as `us`) or `eu`. Cannot be changed after creation: changing it replaces the " +
					"link branding. A link branding with no region in state (imported, or created without " +
					"`region`) is taken to be in the default region, so `eu` replaces it and `global` does not.",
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

	resp, err := sendgrid.RetryOnRateLimit(ctx, d, func() (interface{}, sendgrid.RequestError) {
		return c.CreateLinkBrandingWithOptions(ctx, sendgrid.CreateLinkBrandingOptions{
			Domain:    domain,
			Subdomain: subdomain,
			IsDefault: isDefault,
			Region:    region,
			AutoSSL:   autoSSL,
		})
	})
	if err != nil {
		return diag.FromErr(err)
	}

	link, ok := resp.(*sendgrid.LinkBranding)
	if !ok || link == nil {
		return diag.Errorf("SendGrid returned no link branding for the create request")
	}

	d.SetId(fmt.Sprint(link.ID))

	// Take what the create response says before reading the link back. SendGrid
	// is only known to return the certificate records of an auto_ssl link, its
	// region and auto_ssl in this response; the read keeps what a later response
	// leaves out.
	if err := setLinkBranding(ctx, d, link); err != nil {
		return diag.FromErr(err)
	}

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

	return diag.FromErr(setLinkBranding(ctx, d, link))
}

// setLinkBranding writes a link branding SendGrid returned into state.
func setLinkBranding(ctx context.Context, d *schema.ResourceData, link *sendgrid.LinkBranding) error {
	// SendGrid documents auto_ssl_available without a type. Anything but a
	// boolean reads as false; say so, or a change of the API would go unnoticed.
	if _, isBool := link.AutoSSLAvailable.(bool); link.AutoSSLAvailable != nil && !isBool {
		tflog.Warn(ctx, "SendGrid returned auto_ssl_available in a form the provider does not know; it is read as false",
			map[string]interface{}{
				"link_branding_id":   d.Id(),
				"auto_ssl_available": fmt.Sprintf("%v", link.AutoSSLAvailable),
			})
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

	acme, txt := link.DNS.ACMEChallengeCNAME, link.DNS.CFCustomHostnameTXT

	// The certificate records are needed for as long as an auto_ssl link lives:
	// SendGrid renews the certificate through them. A response that leaves one
	// out must not take it from state, where DNS resources read it by index.
	if d.Get("auto_ssl").(bool) {
		knownACME, knownTXT := knownCertificateRecords(d, link)

		if !hasDNSRecord(acme) {
			acme = knownACME
		}

		if !hasDNSRecord(txt) {
			txt = knownTXT
		}
	}

	records := []*sendgrid.LinkBrandingDNSValue{&link.DNS.DomainCNAME, &link.DNS.OwnerCNAME, acme, txt}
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

	return d.Set("dns", dns)
}

// acmeChallengeHostPrefix starts the host of the CNAME that proves control of
// the branded link's hostname to the certificate authority.
const acmeChallengeHostPrefix = "_acme-challenge."

// knownCertificateRecords returns the certificate records held in state.
//
// The TXT record is the only TXT a link branding has. The CNAME is told from
// the two CNAMEs every link has by its name. Should SendGrid name it another
// way, it is the CNAME that is neither of those two, which can be said only
// while the response names both: a response that leaves one of them out must
// not make that record pass for the certificate's.
func knownCertificateRecords(
	d *schema.ResourceData,
	link *sendgrid.LinkBranding,
) (*sendgrid.LinkBrandingDNSValue, *sendgrid.LinkBrandingDNSValue) {
	var acme, unnamed, txt *sendgrid.LinkBrandingDNSValue

	domainHost, ownerHost := link.DNS.DomainCNAME.Host, link.DNS.OwnerCNAME.Host
	bothNamed := domainHost != "" && ownerHost != ""

	known, _ := d.Get("dns").([]interface{})

	for _, raw := range known {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}

		record := &sendgrid.LinkBrandingDNSValue{}
		record.Type, _ = entry["type"].(string)
		record.Host, _ = entry["host"].(string)
		record.Data, _ = entry["data"].(string)
		record.Valid, _ = entry["valid"].(bool)

		switch {
		case strings.EqualFold(record.Type, "txt"):
			if txt == nil {
				txt = record
			}
		case !strings.EqualFold(record.Type, "cname"):
		case strings.HasPrefix(strings.ToLower(record.Host), acmeChallengeHostPrefix):
			if acme == nil {
				acme = record
			}
		case bothNamed && !strings.EqualFold(record.Host, domainHost) && !strings.EqualFold(record.Host, ownerHost):
			if unnamed == nil {
				unnamed = record
			}
		}
	}

	if acme == nil {
		acme = unnamed
	}

	return acme, txt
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
