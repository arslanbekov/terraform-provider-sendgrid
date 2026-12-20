package sendgrid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type LinkBrandingDNS struct {
	DomainCNAME LinkBrandingDNSValue `json:"domain_cname,omitempty"` //nolint:tagliatelle
	OwnerCNAME  LinkBrandingDNSValue `json:"owner_cname,omitempty"`  //nolint:tagliatelle

	// The two records below are returned only for a link created with auto_ssl:
	// SendGrid uses them to issue and renew the certificate. They are pointers
	// so that a request body, which reuses this type, never carries them.
	ACMEChallengeCNAME  *LinkBrandingDNSValue `json:"acme_challenge_cname,omitempty"`   //nolint:tagliatelle
	CFCustomHostnameTXT *LinkBrandingDNSValue `json:"cf_custom_hostname_txt,omitempty"` //nolint:tagliatelle
}

type LinkBrandingDNSValue struct {
	Valid bool   `json:"valid,omitempty"`
	Type  string `json:"type,omitempty"`
	Host  string `json:"host,omitempty"`
	Data  string `json:"data,omitempty"`
}

// LinkBranding is a Sendgrid domain authentication.
type LinkBranding struct {
	ID        int32           `json:"id,omitempty"`
	UserID    int32           `json:"user_id,omitempty"` //nolint:tagliatelle
	Domain    string          `json:"domain,omitempty"`
	Subdomain string          `json:"subdomain,omitempty"`
	Username  string          `json:"username,omitempty"`
	IsDefault bool            `json:"default"`
	Legacy    bool            `json:"legacy,omitempty"`
	Valid     bool            `json:"valid,omitempty"`
	DNS       LinkBrandingDNS `json:"dns,omitempty"`
	// Region is "global" (also spelled "us") or "eu". It can only be set on create.
	Region string `json:"region,omitempty"`
	// AutoSSL asks SendGrid to provision and renew the certificate for the link.
	// It can only be set on create. A pointer, so a response that does not
	// report it is told apart from one that reports false.
	AutoSSL *bool `json:"auto_ssl,omitempty"` //nolint:tagliatelle
	// AutoSSLAvailable appears once the certificate is issued and live. SendGrid
	// documents the field without a type, so it is decoded as it comes: a value
	// that is not a boolean must not fail the whole read. Use IsAutoSSLAvailable.
	AutoSSLAvailable interface{} `json:"auto_ssl_available,omitempty"` //nolint:tagliatelle
}

// IsAutoSSLAvailable reports whether SendGrid says the link's certificate is issued and live.
func (l *LinkBranding) IsAutoSSLAvailable() bool {
	available, _ := l.AutoSSLAvailable.(bool)

	return available
}

func parseLinkBranding(respBody string) (*LinkBranding, RequestError) {
	var body LinkBranding
	if err := json.Unmarshal([]byte(respBody), &body); err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        fmt.Errorf("failed parsing API key: %w", err),
		}
	}

	return &body, RequestError{StatusCode: http.StatusOK, Err: nil}
}

// CreateLinkBrandingOptions are the settings of a new link branding.
type CreateLinkBrandingOptions struct {
	Domain    string
	Subdomain string
	IsDefault bool
	// Region is "global" (also spelled "us") or "eu". It is sent only when set
	// and cannot be changed afterwards.
	Region string
	// AutoSSL asks SendGrid to provision and renew the certificate of the link.
	// It is sent only when true and cannot be changed afterwards.
	AutoSSL bool
}

// CreateLinkBranding creates an LinkBranding and returns it. Use
// CreateLinkBrandingWithOptions to set a region or auto_ssl.
func (c *Client) CreateLinkBranding(
	ctx context.Context,
	domain string,
	subdomain string,
	isDefault bool,
) (*LinkBranding, RequestError) {
	return c.CreateLinkBrandingWithOptions(ctx, CreateLinkBrandingOptions{
		Domain:    domain,
		Subdomain: subdomain,
		IsDefault: isDefault,
	})
}

// CreateLinkBrandingWithOptions creates an LinkBranding and returns it.
func (c *Client) CreateLinkBrandingWithOptions(
	ctx context.Context,
	opts CreateLinkBrandingOptions,
) (*LinkBranding, RequestError) {
	if opts.Domain == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrNameRequired,
		}
	}

	link := LinkBranding{
		Domain:    opts.Domain,
		Subdomain: opts.Subdomain,
		IsDefault: opts.IsDefault,
		Region:    opts.Region,
	}
	if opts.AutoSSL {
		link.AutoSSL = &opts.AutoSSL
	}

	respBody, statusCode, err := c.Post(ctx, "POST", "/whitelabel/links", link)
	if err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        fmt.Errorf("failed creating API key: %w", err),
		}
	}

	if statusCode >= http.StatusMultipleChoices {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w, status: %d, response: %s", ErrFailedCreatingLinkBranding, statusCode, respBody),
		}
	}

	return parseLinkBranding(respBody)
}

// ReadLinkBranding retrieves an LinkBranding and returns it.
func (c *Client) ReadLinkBranding(ctx context.Context, id string) (*LinkBranding, RequestError) {
	if id == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrLinkBrandingIDRequired,
		}
	}

	respBody, statusCode, err := c.Get(ctx, "GET", "/whitelabel/links/"+id)
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	return parseLinkBranding(respBody)
}

// UpdateLinkBranding edits an LinkBranding and returns it.
func (c *Client) UpdateLinkBranding(ctx context.Context, id string, isDefault bool) (*LinkBranding, RequestError) {
	if id == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrLinkBrandingIDRequired,
		}
	}

	t := LinkBranding{}
	t.IsDefault = isDefault

	respBody, _, err := c.Post(ctx, "PATCH", "/whitelabel/links/"+id, t)
	if err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        err,
		}
	}

	return parseLinkBranding(respBody)
}

func (c *Client) ValidateLinkBranding(ctx context.Context, id string) RequestError {
	if id == "" {
		return RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrLinkBrandingIDRequired,
		}
	}

	_, statusCode, err := c.Post(ctx, "POST", "/whitelabel/links/"+id+"/validate", nil)
	if err != nil || statusCode != 200 {
		return RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	return RequestError{StatusCode: http.StatusOK, Err: nil}
}

// DeleteLinkBranding deletes an LinkBranding.
func (c *Client) DeleteLinkBranding(ctx context.Context, id string) (bool, RequestError) {
	if id == "" {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrLinkBrandingIDRequired,
		}
	}

	responseBody, statusCode, err := c.Get(ctx, "DELETE", "/whitelabel/links/"+id)
	if err != nil {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        err,
		}
	}

	if statusCode >= http.StatusMultipleChoices && statusCode != http.StatusNotFound { // ignore not found
		return false, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w, status: %d, response: %s", ErrFailedDeletingLinkBranding, statusCode, responseBody),
		}
	}

	return true, RequestError{StatusCode: http.StatusOK, Err: nil}
}

// AssociateLinkBrandingSubuser assigns one of the parent account's branded
// links to a subuser.
func (c *Client) AssociateLinkBrandingSubuser(ctx context.Context, linkID, username string) (*LinkBranding, RequestError) {
	if linkID == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrLinkBrandingIDRequired,
		}
	}

	if username == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	respBody, statusCode, err := c.Post(ctx, "POST", "/whitelabel/links/"+linkID+"/subuser",
		map[string]string{"username": username})
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w: %w", ErrFailedAssociatingLinkBrandingSubuser, err),
		}
	}

	if statusCode >= http.StatusMultipleChoices {
		return nil, RequestError{
			StatusCode: statusCode,
			Err: fmt.Errorf("%w, status: %d, response: %s",
				ErrFailedAssociatingLinkBrandingSubuser, statusCode, respBody),
		}
	}

	return parseLinkBranding(respBody)
}

// ReadLinkBrandingSubuser returns the branded link assigned to a subuser. A link
// with no ID means that none is assigned.
func (c *Client) ReadLinkBrandingSubuser(ctx context.Context, username string) (*LinkBranding, RequestError) {
	if username == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	respBody, statusCode, err := c.Get(ctx, "GET", "/whitelabel/links/subuser?username="+url.QueryEscape(username))
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	// SendGrid does not document its answer for a subuser without a branded
	// link. Take an empty body the same way as {}, which parses to a link with no ID.
	if strings.TrimSpace(respBody) == "" {
		return &LinkBranding{}, RequestError{StatusCode: http.StatusOK, Err: nil}
	}

	return parseLinkBranding(respBody)
}

// DisassociateLinkBrandingSubuser removes the branded link assigned to a subuser.
// The API addresses the association by username alone, so the caller decides
// whether the link currently assigned is the one it means to remove.
func (c *Client) DisassociateLinkBrandingSubuser(ctx context.Context, username string) (bool, RequestError) {
	if username == "" {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	_, statusCode, err := c.Get(ctx, "DELETE", "/whitelabel/links/subuser?username="+url.QueryEscape(username))
	if err != nil && statusCode != http.StatusNotFound { // ignore not found
		return false, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w: %w", ErrFailedDisassociatingLinkBrandingSubuser, err),
		}
	}

	return true, RequestError{StatusCode: http.StatusOK, Err: nil}
}
