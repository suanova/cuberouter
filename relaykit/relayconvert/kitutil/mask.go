package kitutil

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

var (
	maskURLPattern    = regexp.MustCompile(`(http|https)://[^\s/$.?#].[^\s]*`)
	maskDomainPattern = regexp.MustCompile(`\b(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}\b`)
	maskIPPattern     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	// maskApiKeyPattern matches patterns like 'api_key:xxx' or "api_key:xxx" to mask the API key value
	maskApiKeyPattern = regexp.MustCompile(`(['"]?)api_key:([^\s'"]+)(['"]?)`)
	// maskAPIKeyHeaderPattern masks hyphenated auth headers such as x-api-key.
	maskAPIKeyHeaderPattern = regexp.MustCompile(`(?i)\b((?:x-)?api-key\s*:\s*)([^\s'"]+)`)
	// maskAuthorizationPattern masks credentials after an Authorization header or
	// assignment while preserving the scheme (e.g. "Authorization: Bearer ***").
	maskAuthorizationPattern = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*)([a-z]+\s+)?([^\s'"]+)`)
	// maskBearerPattern masks standalone "Bearer <token>" values.
	maskBearerPattern = regexp.MustCompile(`(?i)\b(bearer\s+)([a-z0-9._~+/=-]{8,})`)
	// maskSecretTokenPattern masks common sk- prefixed API keys.
	maskSecretTokenPattern = regexp.MustCompile(`(?i)\bsk-[a-z0-9_-]{8,}\b`)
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

func maskIPv6Token(token string) (string, bool) {
	if !strings.Contains(token, ":") {
		return token, false
	}
	trimmed := strings.TrimRight(token, ".")
	if trimmed == "" {
		return token, false
	}
	trailing := token[len(trimmed):]
	for start := 0; ; {
		candidate := trimmed[start:]
		if strings.Contains(candidate, ":") &&
			strings.ContainsAny(candidate, "0123456789abcdefABCDEF") &&
			net.ParseIP(candidate) != nil {
			return trimmed[:start] + "***" + trailing, true
		}
		next := strings.IndexByte(trimmed[start:], ':')
		if next < 0 {
			return token, false
		}
		start += next + 1
	}
}

func maskAPIKeys(str string) string {
	str = maskApiKeyPattern.ReplaceAllString(str, "${1}api_key:***${3}")
	str = maskAPIKeyHeaderPattern.ReplaceAllString(str, "${1}***")
	str = maskAuthorizationPattern.ReplaceAllString(str, "${1}${2}***")
	str = maskBearerPattern.ReplaceAllString(str, "${1}***")
	return maskSecretTokenPattern.ReplaceAllString(str, "***")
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
