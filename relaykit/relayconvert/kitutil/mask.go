package kitutil

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

const credentialValuePattern = `(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s'"]+)`

// Consume a fully masked URL as one match so a credential field cannot
// swallow subsequent query names. Outside URLs, '&' may be part of a secret.
const maskedURLQueryPattern = `https?://\*{3}[\w.*:/-]*\?(?:[\w.~-]+=\*{3}&)+[\w.~-]+=\*{3}(?:\s|$)`

func credentialPattern(prefix string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)` + maskedURLQueryPattern + `|\b(` + prefix + `)(` + credentialValuePattern + `)`)
}

var (
	maskURLPattern    = regexp.MustCompile(`(http|https)://[^\s/$.?#].[^\s]*`)
	maskDomainPattern = regexp.MustCompile(`\b(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}\b`)
	maskIPPattern     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	// maskAPIKeyPattern matches api_key / api-key / x-api-key assignments,
	// including JSON-style quoted header names and values.
	maskAPIKeyPattern = credentialPattern(`(?:x-)?api[_-]?key['"]?\s*[:=]\s*`)
	// maskSecretFieldPattern masks values of common secret-bearing keys such as
	// password, secret and token in plain or JSON-style key/value pairs.
	maskSecretFieldPattern = credentialPattern(`(?:(?:client|access|refresh|auth|id)[_-])?(?:password|passwd|pwd|secret(?:[_-]?key)?|token|credential)['"]?\s*[:=]\s*`)
	// maskAuthorizationPattern masks credentials after an Authorization header or
	// assignment while preserving the scheme (e.g. "Authorization: Bearer ***").
	maskAuthorizationPattern = credentialPattern(`authorization['"]?\s*[:=]\s*(?:[a-z]+\s+)?`)
	// maskBearerPattern matches a Bearer scheme case-insensitively; the token is
	// validated in looksLikeBearerToken so ordinary prose stays intact.
	maskBearerPattern = regexp.MustCompile(`(?i)\b(bearer\s+)([a-z0-9._~+/=-]+)`)
	// maskSecretTokenPattern masks common sk- prefixed API keys.
	maskSecretTokenPattern = regexp.MustCompile(`(?i)\bsk-[a-z0-9_-]+\b`)
)

// maskHostTail returns the tail parts of a domain/host that should be preserved.
// It keeps 2 parts for likely country-code TLDs (e.g., co.uk, com.cn), otherwise keeps only the TLD.
func maskHostTail(parts []string) []string {
	if len(parts) < 2 {
		return parts
	}
	lastPart := parts[len(parts)-1]
	secondLastPart := parts[len(parts)-2]
	if len(lastPart) == 2 && len(secondLastPart) <= 3 {
		// Likely country code TLD like co.uk, com.cn
		return []string{secondLastPart, lastPart}
	}
	return []string{lastPart}
}

// maskHostForURL collapses subdomains and keeps only masked prefix + preserved tail.
// IP literals are masked as a whole so URL hosts never keep part of the address.
// Example: api.openai.com -> ***.com, sub.domain.co.uk -> ***.co.uk,
// 192.168.1.1:8080 -> ***:8080
func maskHostForURL(host string) string {
	hostname := host
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		hostname, port = h, p
	}
	suffix := ""
	if port != "" {
		suffix = ":" + port
	}
	hostname = strings.Trim(hostname, "[]")
	if net.ParseIP(hostname) != nil {
		return "***" + suffix
	}
	parts := strings.Split(hostname, ".")
	if len(parts) < 2 {
		return "***" + suffix
	}
	tail := maskHostTail(parts)
	return "***." + strings.Join(tail, ".") + suffix
}

// maskHostForPlainDomain masks a plain domain and reflects subdomain depth with multiple ***.
// Example: openai.com -> ***.com, api.openai.com -> ***.***.com, sub.domain.co.uk -> ***.***.co.uk
func maskHostForPlainDomain(domain string) string {
	parts := strings.Split(domain, ".")
	if len(parts) < 2 {
		return domain
	}
	tail := maskHostTail(parts)
	numStars := len(parts) - len(tail)
	if numStars < 1 {
		numStars = 1
	}
	stars := strings.TrimSuffix(strings.Repeat("***.", numStars), ".")
	return stars + "." + strings.Join(tail, ".")
}

func maskURLs(str string) string {
	return maskURLPattern.ReplaceAllStringFunc(str, func(urlStr string) string {
		u, err := url.Parse(urlStr)
		if err != nil {
			return "***"
		}

		host := u.Host
		if host == "" {
			return urlStr
		}

		// Mask host with unified logic
		maskedHost := maskHostForURL(host)

		result := u.Scheme + "://" + maskedHost

		// Mask path
		if u.Path != "" && u.Path != "/" {
			pathParts := strings.Split(strings.Trim(u.Path, "/"), "/")
			maskedPathParts := make([]string, len(pathParts))
			for i := range pathParts {
				if pathParts[i] != "" {
					maskedPathParts[i] = "***"
				}
			}
			if len(maskedPathParts) > 0 {
				result += "/" + strings.Join(maskedPathParts, "/")
			}
		} else if u.Path == "/" {
			result += "/"
		}

		// Mask query parameters
		if u.RawQuery != "" {
			values, err := url.ParseQuery(u.RawQuery)
			if err != nil {
				// If can't parse query, just mask the whole query string
				result += "?***"
			} else {
				maskedParams := make([]string, 0, len(values))
				for key := range values {
					maskedParams = append(maskedParams, key+"=***")
				}
				if len(maskedParams) > 0 {
					result += "?" + strings.Join(maskedParams, "&")
				}
			}
		}

		return result
	})
}

func maskDomains(str string) string {
	return maskDomainPattern.ReplaceAllStringFunc(str, func(domain string) string {
		return maskHostForPlainDomain(domain)
	})
}

func maskIPs(str string) string {
	str = maskIPv6(str)
	return maskIPPattern.ReplaceAllString(str, "***.***.***.***")
}

func maskIPv6(str string) string {
	var b strings.Builder
	b.Grow(len(str))
	for i := 0; i < len(str); {
		if isIPv6TokenDelimiter(str[i]) {
			b.WriteByte(str[i])
			i++
			continue
		}
		start := i
		for i < len(str) && !isIPv6TokenDelimiter(str[i]) {
			i++
		}
		token := str[start:i]
		if masked, ok := maskIPv6Token(token); ok {
			b.WriteString(masked)
		} else {
			b.WriteString(token)
		}
	}
	return b.String()
}

func isIPv6TokenDelimiter(b byte) bool {
	if b <= ' ' || b >= 0x7f {
		return true
	}
	switch b {
	case ',', ';', '(', ')', '[', ']', '{', '}', '<', '>', '"', '\'', '`',
		'=', '|', '\\', '/', '!', '?', '#', '%':
		return true
	}
	return false
}

const maxIPv6LiteralBytes = 45

func maskIPv6Token(token string) (string, bool) {
	if !strings.Contains(token, ":") {
		return token, false
	}
	if masked, ok := maskIPv6LiteralInToken(token); ok {
		return masked, true
	}
	// Retry without trailing sentence punctuation. A valid compressed address
	// ending in "::" already matched in the intact pass, so only periods and a
	// single trailing colon are peeled here.
	withoutPeriods := strings.TrimRight(token, ".")
	if withoutPeriods != token {
		if masked, ok := maskIPv6LiteralInToken(withoutPeriods); ok {
			return masked + token[len(withoutPeriods):], true
		}
	}
	trimmed := strings.TrimSuffix(withoutPeriods, ":")
	if trimmed != withoutPeriods {
		if masked, ok := maskIPv6LiteralInToken(trimmed); ok {
			return masked + token[len(trimmed):], true
		}
	}
	return token, false
}

func maskIPv6LiteralInToken(token string) (string, bool) {
	// Candidate starts are the token start and each byte after a colon (to
	// handle label prefixes like "ip:2001:db8::1"). Each candidate is bounded
	// to the longest possible IPv6 literal so colon-heavy text stays linear.
	for start := 0; start < len(token); {
		end := start + maxIPv6LiteralBytes
		if end > len(token) {
			end = len(token)
		}
		candidate := token[start:end]
		if strings.Contains(candidate, ":") &&
			strings.ContainsAny(candidate, "0123456789abcdefABCDEF") &&
			net.ParseIP(candidate) != nil {
			return token[:start] + "***" + token[start+len(candidate):], true
		}
		next := strings.IndexByte(token[start:], ':')
		if next < 0 {
			break
		}
		start += next + 1
	}
	return token, false
}

func maskAPIKeys(str string) string {
	str = replaceCredentialValues(str, maskAPIKeyPattern)
	str = replaceCredentialValues(str, maskSecretFieldPattern)
	str = replaceCredentialValues(str, maskAuthorizationPattern)
	str = maskBearerPattern.ReplaceAllStringFunc(str, func(match string) string {
		parts := maskBearerPattern.FindStringSubmatch(match)
		if len(parts) != 3 || !looksLikeBearerToken(parts[2]) {
			return match
		}
		return parts[1] + "***"
	})
	return maskSecretTokenPattern.ReplaceAllString(str, "***")
}

func replaceCredentialValues(str string, pattern *regexp.Regexp) string {
	return pattern.ReplaceAllStringFunc(str, func(match string) string {
		parts := pattern.FindStringSubmatch(match)
		if len(parts) != 3 || parts[1] == "" {
			return match
		}
		value := parts[2]
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			quote := value[:1]
			return parts[1] + quote + "***" + quote
		}
		return parts[1] + "***"
	})
}

func looksLikeBearerToken(token string) bool {
	if len(token) >= 8 {
		return true
	}
	return strings.ContainsAny(token, "0123456789._~+/=-")
}

// MaskSensitiveInfo masks sensitive information like URLs, IPs, and domain names in a string
// Example:
// http://example.com -> http://***.com
// https://api.test.org/v1/users/123?key=secret -> https://***.org/***/***/?key=***
// https://sub.domain.co.uk/path/to/resource -> https://***.co.uk/***/***
// 192.168.1.1 -> ***.***.***.***
// openai.com -> ***.com
// www.openai.com -> ***.***.com
// api.openai.com -> ***.***.com
func MaskSensitiveInfo(str string) string {
	str = maskURLs(str)
	str = maskAPIKeys(str)
	str = maskDomains(str)
	return maskIPs(str)
}

// MaskSensitiveURLsAndKeys masks URLs, IP addresses, and api_key values while
// leaving bare dotted identifiers such as "response.format" intact. Use it for
// structured fields whose dotted text is an identifier rather than a hostname.
func MaskSensitiveURLsAndKeys(str string) string {
	str = maskURLs(str)
	str = maskAPIKeys(str)
	return maskIPs(str)
}
