# Resources and Data Sources

This document provides a complete reference for all resources and data sources available in the SendGrid Terraform provider.

## Resources

### sendgrid_teammate

Manages SendGrid teammates with comprehensive support for both regular and SSO users, including pending invitation handling.

**Key Features:**

- Support for both regular and SSO teammates
- Automatic handling of pending invitations
- Comprehensive scope management
- Built-in retry logic for rate limiting
- **Important**: Name fields (`first_name`, `last_name`) are editable only for SSO users; for non-SSO users they are read-only and populated from SendGrid profile

**Example:**

```hcl
resource "sendgrid_teammate" "developer" {
  email      = "developer@example.com"
  first_name = "John"        # Only for SSO users
  last_name  = "Doe"         # Only for SSO users
  is_admin   = false
  is_sso     = true
  scopes     = ["mail.send", "templates.read"]
}
```

**Arguments:**

- `email` (Required) - Email address of the teammate
- `first_name` (Optional) - First name (required for SSO users, read-only for non-SSO users)
- `last_name` (Optional) - Last name (required for SSO users, read-only for non-SSO users)
- `is_admin` (Required) - Whether the teammate has admin privileges
- `is_sso` (Required) - Whether this is an SSO user
- `scopes` (Optional) - List of permission scopes (ignored if is_admin is true)
- `username` (Optional) - Username for the teammate (read-only for pending users)

**Attributes:**

- `user_status` - Status of the user ("active" or "pending")

### sendgrid_template

Manages SendGrid transactional email templates.

**Example:**

```hcl
resource "sendgrid_template" "welcome" {
  name       = "Welcome Email"
  generation = "dynamic"
}
```

### sendgrid_template_version

Manages versions of SendGrid templates.

**Example:**

```hcl
resource "sendgrid_template_version" "welcome_v1" {
  template_id = sendgrid_template.welcome.id
  name        = "Welcome v1"
  subject     = "Welcome to our service!"
  html_content = "<h1>Welcome!</h1>"
  active      = 1
}
```

### sendgrid_api_key

Manages SendGrid API keys with specific scopes.

**Example:**

```hcl
resource "sendgrid_api_key" "mail_send" {
  name   = "Mail Send Key"
  scopes = ["mail.send"]
}
```

### sendgrid_domain_authentication

Manages domain authentication (formerly domain whitelabel).

**Example:**

```hcl
resource "sendgrid_domain_authentication" "example" {
  domain           = "mail.example.com"
  subdomain        = "em"
  is_default       = true
  automatic_security = true
}
```

Set `region = "eu"` for an EU-pinned domain. The region can only be set at creation: changing it replaces the domain. SendGrid does not report the region, so a domain with no region in state (imported, or created without `region`) is taken to be in the default region: `region = "eu"` plans a replacement for it, because the provider cannot confirm that it is in the EU, and `region = "global"` changes nothing. For an imported domain that is in the EU already, leave `region` out or add `lifecycle { ignore_changes = [region] }`.

### sendgrid_domain_authentication_subuser

Assigns an authenticated domain of the parent account to a subuser, so the subuser sends from the parent's validated domain without new DNS records.

- A subuser can hold up to five domains. Each resource manages one of them and leaves the others alone, so several resources can assign several domains to one subuser.
- `domain_id` changes in place: the new domain is assigned before the previous one is removed. A subuser that already holds five domains has no room for the new one, so remove one first. `username` forces replacement.
- When the domain is no longer assigned to the subuser, the provider removes the resource from state and the next apply assigns it again. Destroying the resource removes its own domain and no other.
- Import by `domainID/username`. A bare `username` works only when the subuser has exactly one domain.

**Example:**

```hcl
resource "sendgrid_domain_authentication_subuser" "team" {
  domain_id = data.sendgrid_domain_authentication.app.id
  username  = sendgrid_subuser.team.username
}
```

### sendgrid_link_branding

Manages link branding (formerly link whitelabel).

Set `auto_ssl = true` to have SendGrid provision and renew the SSL certificate of the branded link; `dns` then also holds the CNAME and TXT records the certificate needs, and `auto_ssl_available` reports when it is live. Set `region = "eu"` for an EU-pinned link branding. Both can only be set at creation: changing either one replaces the link branding.

SendGrid does not report the region, so a link branding with no region in state (imported, or created without `region`) is taken to be in the default region: `region = "eu"` plans a replacement for it, because the provider cannot confirm that it is in the EU, and `region = "global"` or `"us"` changes nothing. For an imported link branding that is in the EU already, leave `region` out or add `lifecycle { ignore_changes = [region] }`. `us` and `global` are the same region.

**Example:**

```hcl
resource "sendgrid_link_branding" "example" {
  domain    = "links.example.com"
  subdomain = "mail"
  is_default = true
}
```

### sendgrid_link_branding_subuser

Assigns a link branding of the parent account to a subuser, so the subuser's tracked links use the parent's validated branded domain without new DNS records. `link_id` changes in place; `username` forces replacement.

A subuser holds one assigned link branding, so assigning one takes away the one the subuser has. The provider first checks that the new link branding exists and is validated, and puts the previous one back if SendGrid still refuses the new one or accepts the request without assigning it. When another link branding is assigned to the subuser outside Terraform, the provider removes the resource from state with a warning: the next apply assigns the configured link branding again, and destroying the resource leaves the other link branding in place.

**Example:**

```hcl
resource "sendgrid_link_branding_subuser" "team" {
  link_id  = sendgrid_link_branding.example.id
  username = sendgrid_subuser.team.username
}
```

### sendgrid_parse_webhook

Manages inbound parse webhooks.

**Example:**

```hcl
resource "sendgrid_parse_webhook" "example" {
  hostname    = "parse.example.com"
  url         = "https://api.example.com/parse"
  spam_check  = true
  send_raw    = false
}
```

### sendgrid_event_webhook

Manages event webhooks.

**Example:**

```hcl
resource "sendgrid_event_webhook" "example" {
  url     = "https://api.example.com/webhook"
  enabled = true

  delivered          = true
  processed          = true
  open               = true
  click              = true
  bounce             = true
  deferred           = true
  dropped            = true
  spam_report        = true
  unsubscribe        = true
  group_unsubscribe  = true
  group_resubscribe  = true
}
```

### sendgrid_unsubscribe_group

Manages unsubscribe groups.

**Example:**

```hcl
resource "sendgrid_unsubscribe_group" "marketing" {
  name        = "Marketing Emails"
  description = "Marketing and promotional emails"
  is_default  = false
}
```

## Data Sources

### sendgrid_teammate

Retrieves information about an existing teammate.

**Example:**

```hcl
data "sendgrid_teammate" "existing" {
  email = "teammate@example.com"
}
```

### sendgrid_template

Retrieves information about an existing template.

**Example:**

```hcl
data "sendgrid_template" "existing" {
  name = "Welcome Email"
}
```

### sendgrid_domain_authentication

Retrieves an authenticated domain of the parent account by `domain`, and by `subdomain` when several share the same domain.

**Example:**

```hcl
data "sendgrid_domain_authentication" "existing" {
  domain    = "mail.example.com"
  subdomain = "em"
}
```

## Important Notes

### Teammate Management

1. **Pending Users**: When creating non-SSO teammates, SendGrid sends invitation emails. Users appear as "pending" until they accept the invitation.

2. **SSO vs Regular Users**:

   - SSO users require `first_name` and `last_name`
   - Regular users don't support these fields
   - The provider automatically handles these differences

3. **Scopes**: Some scopes are managed automatically by SendGrid (`2fa_exempt`, `2fa_required`, `sender_verification_legacy`) and should not be included in your configuration.

### Rate Limiting

All resources include built-in retry logic with exponential backoff to handle SendGrid's rate limits gracefully.

### Authentication

Resources inherit authentication from the provider configuration. See [Authentication Guide](AUTHENTICATION.md) for details.

## Migration Notes

When upgrading from older versions, see the [Migration Guide](../MIGRATION_GUIDE.md) for breaking changes and upgrade instructions.
