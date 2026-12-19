package sendgrid

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
)

type DomainAuthenticationDNS struct {
	MailCNAME    DomainAuthenticationDNSValue `json:"mail_cname,omitempty"` //nolint:tagliatelle
	DKIM1        DomainAuthenticationDNSValue `json:"dkim1,omitempty"`
	DKIM2        DomainAuthenticationDNSValue `json:"dkim2,omitempty"`
	MailServer   DomainAuthenticationDNSValue `json:"mail_server,omitempty"`   //nolint:tagliatelle
	SubDomainSPF DomainAuthenticationDNSValue `json:"subdomain_spf,omitempty"` //nolint:tagliatelle
	DKIM         DomainAuthenticationDNSValue `json:"dkim,omitempty"`
}

type DomainAuthenticationDNSValue struct {
	Valid bool   `json:"valid,omitempty"`
	Type  string `json:"type,omitempty"`
	Host  string `json:"host,omitempty"`
	Data  string `json:"data,omitempty"`
}

// DomainAuthentication is a Sendgrid domain authentication.
type DomainAuthentication struct { //nolint:maligned
	ID                 int32                   `json:"id,omitempty"`
	UserID             int32                   `json:"user_id,omitempty"` //nolint:tagliatelle
	Domain             string                  `json:"domain,omitempty"`
	Subdomain          string                  `json:"subdomain,omitempty"`
	Username           string                  `json:"username,omitempty"`
	IPs                []string                `json:"ips,omitempty"`
	CustomSPF          bool                    `json:"custom_spf"` //nolint:tagliatelle
	IsDefault          bool                    `json:"default"`
	AutomaticSecurity  bool                    `json:"automatic_security"`   //nolint:tagliatelle
	CustomDKIMSelector string                  `json:"custom_dkim_selector"` //nolint:tagliatelle
	Legacy             bool                    `json:"legacy,omitempty"`
	Valid              bool                    `json:"valid,omitempty"`
	DNS                DomainAuthenticationDNS `json:"dns,omitempty"`
	// Region is "global" or "eu". It can only be set on create.
	Region string `json:"region,omitempty"`
}

func ParseDomainAuthentication(respBody string) (*DomainAuthentication, RequestError) {
	var body DomainAuthentication
	if err := json.Unmarshal([]byte(respBody), &body); err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        fmt.Errorf("failed parsing API key: %w", err),
		}
	}

	return &body, RequestError{StatusCode: http.StatusOK, Err: nil}
}

// CreateDomainAuthenticationOptions are the settings of a new authenticated domain.
type CreateDomainAuthenticationOptions struct {
	Domain             string
	Subdomain          string
	IPs                []string
	CustomSPF          bool
	IsDefault          bool
	AutomaticSecurity  bool
	CustomDKIMSelector string
	// Region is "global" or "eu". It is sent only when set and cannot be
	// changed afterwards.
	Region string
}

// CreateDomainAuthentication creates an DomainAuthentication and returns it.
// Use CreateDomainAuthenticationWithOptions to set a region.
func (c *Client) CreateDomainAuthentication(
	ctx context.Context,
	domain string,
	subdomain string,
	ips []string,
	customSpf bool,
	isDefault bool,
	automaticSecurity bool,
	customDKIMSelector string,
) (*DomainAuthentication, RequestError) {
	return c.CreateDomainAuthenticationWithOptions(ctx, CreateDomainAuthenticationOptions{
		Domain:             domain,
		Subdomain:          subdomain,
		IPs:                ips,
		CustomSPF:          customSpf,
		IsDefault:          isDefault,
		AutomaticSecurity:  automaticSecurity,
		CustomDKIMSelector: customDKIMSelector,
	})
}

// CreateDomainAuthenticationWithOptions creates an DomainAuthentication and returns it.
func (c *Client) CreateDomainAuthenticationWithOptions(
	ctx context.Context,
	opts CreateDomainAuthenticationOptions,
) (*DomainAuthentication, RequestError) {
	if opts.Domain == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrNameRequired,
		}
	}

	respBody, statusCode, err := c.Post(ctx, "POST", "/whitelabel/domains", DomainAuthentication{
		Domain:             opts.Domain,
		Subdomain:          opts.Subdomain,
		IPs:                opts.IPs,
		CustomSPF:          opts.CustomSPF,
		IsDefault:          opts.IsDefault,
		AutomaticSecurity:  opts.AutomaticSecurity,
		CustomDKIMSelector: opts.CustomDKIMSelector,
		Region:             opts.Region,
	})
	if err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        fmt.Errorf("failed creating domain authentication: %w", err),
		}
	}

	if statusCode >= http.StatusMultipleChoices {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w, status: %d, response: %s", ErrFailedCreatingDomainAuthentication, statusCode, respBody),
		}
	}

	return ParseDomainAuthentication(respBody)
}

// ReadDomainAuthentication retrieves an DomainAuthentication and returns it.
func (c *Client) ReadDomainAuthentication(ctx context.Context, id string) (*DomainAuthentication, RequestError) {
	if id == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrDomainAuthenticationIDRequired,
		}
	}

	respBody, statusCode, err := c.Get(ctx, "GET", "/whitelabel/domains/"+id)
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	return ParseDomainAuthentication(respBody)
}

// UpdateDomainAuthentication edits an DomainAuthentication and returns it.
func (c *Client) UpdateDomainAuthentication(
	ctx context.Context,
	id string,
	isDefault bool,
	customSPF bool,
) (*DomainAuthentication, RequestError) {
	if id == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrDomainAuthenticationIDRequired,
		}
	}

	t := DomainAuthentication{}
	t.IsDefault = isDefault
	t.CustomSPF = customSPF

	respBody, _, err := c.Post(ctx, "PATCH", "/whitelabel/domains/"+id, t)
	if err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        err,
		}
	}

	return ParseDomainAuthentication(respBody)
}

func (c *Client) ValidateDomainAuthentication(ctx context.Context, id string) RequestError {
	if id == "" {
		return RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrDomainAuthenticationIDRequired,
		}
	}

	respBody, statusCode, err := c.Post(ctx, "POST", "/whitelabel/domains/"+id+"/validate", map[string]interface{}{})
	if err != nil {
		return RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	if statusCode != http.StatusOK {
		return RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("unexpected status code %d: %s", statusCode, respBody),
		}
	}

	res, err := unmarshal(respBody)
	if err != nil {
		return RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        err,
		}
	}

	if valid, ok := res["valid"].(bool); ok && !valid {
		return RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        fmt.Errorf("%w: %s", ErrDomainAuthenticationValidationFailed, respBody),
		}
	}

	return RequestError{StatusCode: http.StatusOK, Err: nil}
}

func unmarshal(respBody string) (map[string]interface{}, error) {
	var j map[string]interface{}
	if err := json.Unmarshal([]byte(respBody), &j); err != nil {
		log.Printf("JSON Unmarshalling of the response body: %s, failed with: %s,",
			respBody, err)
		return nil, err
	}
	return j, nil
}

// DeleteDomainAuthentication deletes an DomainAuthentication.
func (c *Client) DeleteDomainAuthentication(ctx context.Context, id string) (bool, RequestError) {
	if id == "" {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrDomainAuthenticationIDRequired,
		}
	}

	responseBody, statusCode, err := c.Get(ctx, "DELETE", "/whitelabel/domains/"+id)
	if err != nil {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        err,
		}
	}

	if statusCode >= http.StatusMultipleChoices && statusCode != http.StatusNotFound { // ignore not found
		return false, RequestError{
			StatusCode: statusCode,
			Err: fmt.Errorf("%w, status: %d, response: %s",
				ErrFailedDeletingDomainAuthentication, statusCode, responseBody),
		}
	}

	return true, RequestError{StatusCode: http.StatusOK, Err: nil}
}

// domainAuthenticationsPageSize is the page size for GET /whitelabel/domains; the
// endpoint paginates, so every page is read before a caller can trust a match.
const domainAuthenticationsPageSize = 50

// ReadDomainAuthentications lists the account's authenticated domains, optionally
// filtered by domain name and with subuser-owned domains excluded.
func (c *Client) ReadDomainAuthentications(
	ctx context.Context,
	domain string,
	excludeSubusers bool,
) ([]DomainAuthentication, RequestError) {
	var all []DomainAuthentication

	for offset := 0; ; offset += domainAuthenticationsPageSize {
		query := url.Values{}
		query.Set("limit", fmt.Sprint(domainAuthenticationsPageSize))
		query.Set("offset", fmt.Sprint(offset))

		if domain != "" {
			query.Set("domain", domain)
		}

		if excludeSubusers {
			query.Set("exclude_subusers", "true")
		}

		respBody, statusCode, err := c.Get(ctx, "GET", "/whitelabel/domains?"+query.Encode())
		if err != nil {
			return nil, RequestError{
				StatusCode: statusCode,
				Err:        err,
			}
		}

		var page []DomainAuthentication
		if err := json.Unmarshal([]byte(respBody), &page); err != nil {
			return nil, RequestError{
				StatusCode: http.StatusInternalServerError,
				Err:        fmt.Errorf("failed parsing domain authentications: %w", err),
			}
		}

		all = append(all, page...)

		if len(page) < domainAuthenticationsPageSize {
			return all, RequestError{StatusCode: http.StatusOK, Err: nil}
		}
	}
}

// AssociateDomainAuthenticationSubuser assigns one of the parent account's
// authenticated domains to a subuser through SendGrid's single-domain request.
// SendGrid does not document what it does with a domain the subuser already
// has; AddDomainAuthenticationSubuser keeps it.
func (c *Client) AssociateDomainAuthenticationSubuser(
	ctx context.Context,
	domainID string,
	username string,
) (*DomainAuthentication, RequestError) {
	return c.associateDomainAuthenticationSubuser(ctx, domainID, username, "/subuser")
}

// AddDomainAuthenticationSubuser assigns one of the parent account's
// authenticated domains to a subuser next to the domains the subuser already
// has. A subuser can hold up to five.
func (c *Client) AddDomainAuthenticationSubuser(
	ctx context.Context,
	domainID string,
	username string,
) (*DomainAuthentication, RequestError) {
	return c.associateDomainAuthenticationSubuser(ctx, domainID, username, "/subuser:add")
}

func (c *Client) associateDomainAuthenticationSubuser(
	ctx context.Context,
	domainID string,
	username string,
	endpoint string,
) (*DomainAuthentication, RequestError) {
	if domainID == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrDomainAuthenticationIDRequired,
		}
	}

	if username == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	respBody, statusCode, err := c.Post(ctx, "POST", "/whitelabel/domains/"+domainID+endpoint,
		map[string]string{"username": username})
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w: %w", ErrFailedAssociatingDomainAuthenticationSubuser, err),
		}
	}

	if statusCode >= http.StatusMultipleChoices {
		return nil, RequestError{
			StatusCode: statusCode,
			Err: fmt.Errorf("%w, status: %d, response: %s",
				ErrFailedAssociatingDomainAuthenticationSubuser, statusCode, respBody),
		}
	}

	return ParseDomainAuthentication(respBody)
}

// ReadDomainAuthenticationSubuser returns the authenticated domain assigned to a
// subuser. A domain with no ID means that none is assigned. A subuser can hold
// several domains, and this call returns one of them: see
// ReadDomainAuthenticationsSubuser for all.
func (c *Client) ReadDomainAuthenticationSubuser(ctx context.Context, username string) (*DomainAuthentication, RequestError) {
	if username == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	respBody, statusCode, err := c.Get(ctx, "GET", "/whitelabel/domains/subuser?username="+url.QueryEscape(username))
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	// SendGrid does not document its answer for a subuser without a domain. Take
	// an empty body the same way as {}, which parses to a domain with no ID.
	if strings.TrimSpace(respBody) == "" {
		return &DomainAuthentication{}, RequestError{StatusCode: http.StatusOK, Err: nil}
	}

	return ParseDomainAuthentication(respBody)
}

// ReadDomainAuthenticationsSubuser returns every authenticated domain assigned to
// a subuser, which can hold up to five.
func (c *Client) ReadDomainAuthenticationsSubuser(
	ctx context.Context,
	username string,
) ([]DomainAuthentication, RequestError) {
	if username == "" {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	respBody, statusCode, err := c.Get(ctx, "GET",
		"/whitelabel/domains/subuser/all?username="+url.QueryEscape(username))
	if err != nil {
		return nil, RequestError{
			StatusCode: statusCode,
			Err:        err,
		}
	}

	if strings.TrimSpace(respBody) == "" {
		return nil, RequestError{StatusCode: http.StatusOK, Err: nil}
	}

	var auths []DomainAuthentication
	if err := json.Unmarshal([]byte(respBody), &auths); err != nil {
		return nil, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        fmt.Errorf("failed parsing domain authentications: %w", err),
		}
	}

	return auths, RequestError{StatusCode: http.StatusOK, Err: nil}
}

// DisassociateDomainAuthenticationSubuser removes one assigned authenticated domain from a subuser.
// Scoped by domain ID so a drifted or multi-domain subuser never loses an association this call does not own.
func (c *Client) DisassociateDomainAuthenticationSubuser(ctx context.Context, domainID, username string) (bool, RequestError) {
	if domainID == "" {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrDomainAuthenticationIDRequired,
		}
	}

	if username == "" {
		return false, RequestError{
			StatusCode: http.StatusInternalServerError,
			Err:        ErrUsernameRequired,
		}
	}

	_, statusCode, err := c.Get(ctx, "DELETE",
		"/whitelabel/domains/"+domainID+"/subuser?username="+url.QueryEscape(username))
	if err != nil && statusCode != http.StatusNotFound { // ignore not found
		return false, RequestError{
			StatusCode: statusCode,
			Err:        fmt.Errorf("%w: %w", ErrFailedDisassociatingDomainAuthenticationSubuser, err),
		}
	}

	return true, RequestError{StatusCode: http.StatusOK, Err: nil}
}
