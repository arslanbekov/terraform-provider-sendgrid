# Basic link branding for click tracking
resource "sendgrid_link_branding" "main" {
  domain     = "links.mycompany.com"
  subdomain  = "click"
  is_default = true
}

# Marketing-specific link branding
resource "sendgrid_link_branding" "marketing" {
  domain     = "marketing.mycompany.com"
  subdomain  = "track"
  is_default = false
}

# Link branding with a SendGrid-managed SSL certificate, so that tracked links
# are served over HTTPS. `auto_ssl` can only be set when the link branding is
# created: turning it on for an existing one replaces it.
resource "sendgrid_link_branding" "secure" {
  domain    = "mycompany.com"
  subdomain = "links"
  auto_ssl  = true

  # The DNS records below are read by index. Fail with a clear message, not
  # with "Invalid index", if SendGrid returns fewer than the four records an
  # auto_ssl link needs.
  lifecycle {
    postcondition {
      condition     = length(self.dns) == 4
      error_message = "SendGrid did not return all four DNS records required for Auto SSL."
    }
  }
}

# With `auto_ssl`, `dns` holds four records: the two link branding CNAMEs, then
# the CNAME and TXT records SendGrid needs to issue and renew the certificate.
# Publish all four before validating; `auto_ssl_available` turns true once the
# certificate is issued and live. If the domain has CAA records, they must allow
# the certificate authorities SendGrid uses. Route53 is shown; any DNS provider works.
resource "aws_route53_record" "link_branding_secure" {
  count = 4

  zone_id = var.route53_zone_id
  name    = sendgrid_link_branding.secure.dns[count.index].host
  type    = upper(sendgrid_link_branding.secure.dns[count.index].type)
  ttl     = 300
  records = [sendgrid_link_branding.secure.dns[count.index].data]
}

# EU-pinned link branding. The region cannot be changed after creation: adding
# `region = "eu"` to a link branding that exists replaces it.
resource "sendgrid_link_branding" "eu" {
  domain    = "eu.mycompany.com"
  subdomain = "click"
  region    = "eu"
}
