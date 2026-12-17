package common

// SMS verification is a second delivery channel for registration and phone
// binding codes. It speaks to 算丰云 USMS through the vendor's official Go
// SDK: the gateway signs every request with the account's key pair, and the
// hand-rolled variant of that signature is rejected with RetCode 171
// ("Signature VerifyAC Error") whenever the key is not a classic 32-hex one.
// Letting the SDK build the request keeps us on the wire format the gateway
// actually accepts.
//
// The message is a template message. Template variables are positional and
// their number is fixed by the approved template: sending a parameter the
// template does not declare is rejected (RetCode 18003). UsmsTemplateParams
// names them in order, using {code} for the verification code and {minutes}
// for the validity window.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ucloud/ucloud-sdk-go/services/usms"
	"github.com/ucloud/ucloud-sdk-go/ucloud"
	"github.com/ucloud/ucloud-sdk-go/ucloud/auth"
)

var (
	SmsVerificationEnabled = false
	// SmsDebugMode logs the code instead of spending a message. It must stay
	// off in production.
	SmsDebugMode = false

	// UsmsEndpoint overrides the SDK's built-in gateway. Keep it empty: the
	// brand domain (api.usuanova.com) resolves to the same address but the
	// gateway routes by Host, and that partition does not know this account
	// (RetCode 172).
	UsmsEndpoint       = ""
	UsmsPublicKey      = ""
	UsmsPrivateKey     = ""
	UsmsProjectId      = ""
	UsmsTemplateId     = ""
	UsmsSigContent     = ""
	UsmsTemplateParams = "{code}"
	UsmsTimeoutSeconds = 8
)

// ErrSmsNotConfigured is returned when SMS verification is switched on but
// the gateway credentials are missing. Failing loudly beats accepting a code
// the user never received.
var ErrSmsNotConfigured = errors.New("sms provider is not configured")

// UsmsSettings is a snapshot of the database-backed options, with whitespace
// trimmed. A value pasted from a console can carry a trailing newline, which
// changes the signature while looking identical in the form.
type UsmsSettings struct {
	Endpoint       string
	PublicKey      string
	PrivateKey     string
	ProjectID      string
	TemplateID     string
	Signature      string
	TemplateParams []string
	Timeout        time.Duration
}

// CurrentUsmsSettings reads the live options. They are read on every send so
// an administrator can fix a key from the settings page without a restart.
func CurrentUsmsSettings() UsmsSettings {
	timeout := time.Duration(UsmsTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	return UsmsSettings{
		Endpoint:       strings.TrimSpace(UsmsEndpoint),
		PublicKey:      strings.TrimSpace(UsmsPublicKey),
		PrivateKey:     strings.TrimSpace(UsmsPrivateKey),
		ProjectID:      strings.TrimSpace(UsmsProjectId),
		TemplateID:     strings.TrimSpace(UsmsTemplateId),
		Signature:      strings.TrimSpace(UsmsSigContent),
		TemplateParams: SplitTemplateParams(UsmsTemplateParams),
		Timeout:        timeout,
	}
}

// SplitTemplateParams turns the configured comma-separated variable list into
// the positional list the SDK sends. {code} is the default so a fresh install
// matches the most common single-variable template.
func SplitTemplateParams(spec string) []string {
	parts := strings.Split(spec, ",")
	params := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			params = append(params, value)
		}
	}
	if len(params) == 0 {
		return []string{"{code}"}
	}
	return params
}

// SendSmsVerificationCode delivers one verification code.
func SendSmsVerificationCode(phone string, code string) error {
	if SmsDebugMode {
		SysLog(fmt.Sprintf("WARN [sms-debug] verification sms suppressed to=%s code=%s", MaskPhone(phone), code))
		return nil
	}

	settings := CurrentUsmsSettings()
	if settings.PublicKey == "" || settings.PrivateKey == "" || settings.TemplateID == "" {
		return ErrSmsNotConfigured
	}

	client := NewUsmsClient(settings)
	req := client.NewSendUSMSMessageRequest()
	// The gateway documents "(86)13812345678"; a leading "+" is read as part
	// of the number and rejected as invalid (RetCode 18014).
	req.PhoneNumbers = []string{GatewayPhone(phone)}
	req.TemplateId = ucloud.String(settings.TemplateID)
	req.TemplateParams = RenderTemplateParams(settings.TemplateParams, code, VerificationValidMinutes)
	if settings.Signature != "" {
		req.SigContent = ucloud.String(settings.Signature)
	}

	res, err := client.SendUSMSMessage(req)
	if err != nil {
		// The service response shadows the embedded field with its own
		// Message, so the SDK error alone does not say why it was rejected.
		if res != nil && strings.TrimSpace(res.Message) != "" {
			return fmt.Errorf("usms: %w: %s", err, res.Message)
		}
		return fmt.Errorf("usms: %w", err)
	}
	return nil
}

// NewUsmsClient builds a client from one settings snapshot.
func NewUsmsClient(settings UsmsSettings) *usms.USMSClient {
	config := ucloud.NewConfig()
	// NewConfig already points BaseUrl at the public gateway. Only an
	// explicit override replaces it.
	if settings.Endpoint != "" {
		config.BaseUrl = settings.Endpoint
	}
	// An empty ProjectId is left alone: the SDK omits it, which is what a
	// primary account needs, and a blank string would be rejected (292).
	config.ProjectId = settings.ProjectID
	config.Timeout = settings.Timeout

	credential := auth.NewCredential()
	credential.PublicKey = settings.PublicKey
	credential.PrivateKey = settings.PrivateKey

	return usms.NewClient(&config, &credential)
}

// RenderTemplateParams turns the configured variable list into the values the
// gateway expects. Unknown placeholders pass through unchanged so a template
// with fixed words can still be described in configuration.
func RenderTemplateParams(specs []string, code string, minutes int) []string {
	params := make([]string, 0, len(specs))
	for _, spec := range specs {
		switch strings.TrimSpace(spec) {
		case "{code}":
			params = append(params, code)
		case "{minutes}":
			params = append(params, strconv.Itoa(minutes))
		default:
			params = append(params, spec)
		}
	}
	return params
}

// GatewayPhone rewrites the stored E.164 number into the form the gateway
// documents: "(86)13812345678". A gateway that receives "+8613812345678"
// treats the plus sign as part of the number and rejects it as invalid
// (RetCode 18014), so the conversion is not cosmetic.
//
// Numbers without a "+" are passed through untouched: the gateway reads a bare
// number as a mainland mobile.
func GatewayPhone(phone string) string {
	value := strings.TrimSpace(phone)
	if strings.HasPrefix(value, "(") {
		// Already in "(cc)number" form.
		return value
	}
	if strings.HasPrefix(value, "+") {
		value = value[1:]
	} else if strings.HasPrefix(value, "00") {
		value = value[2:]
	} else {
		return value
	}
	digits := digitsOnly(value)
	if digits == "" {
		return phone
	}
	code, rest := splitCountryCode(digits)
	if rest == "" {
		return phone
	}
	return "(" + code + ")" + rest
}

// countryCodes is the set this service can plausibly see, longest first so the
// match is greedy (852 must win over 85, which is not a code but a prefix).
var countryCodes = []string{
	"886", "852", "853", "855", "856",
	"1", "7", "20", "27", "30", "31", "32", "33", "34", "36", "39",
	"40", "41", "43", "44", "45", "46", "47", "48", "49",
	"51", "52", "53", "54", "55", "56", "57", "58",
	"60", "61", "62", "63", "64", "65", "66",
	"81", "82", "84", "86", "90", "91", "92", "93", "94", "95", "98",
}

func splitCountryCode(digits string) (string, string) {
	for _, code := range countryCodes {
		if strings.HasPrefix(digits, code) && len(digits) > len(code) {
			return code, digits[len(code):]
		}
	}
	return "", ""
}

// NormalizePhone rewrites the forms people type into E.164 (+86...).
//
// Accepts "13812345678", "(86)13812345678", "008613812345678" and
// "+86 138 1234 5678". A bare eleven-digit number is read as a mainland
// mobile number, which is the only case where guessing is safe.
func NormalizePhone(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	replacer := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "")
	value = replacer.Replace(value)

	if strings.HasPrefix(value, "+") {
		return "+" + digitsOnly(value[1:])
	}
	if strings.HasPrefix(value, "00") {
		value = value[2:]
	}
	digits := digitsOnly(value)
	if digits == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(digits, "86") && len(digits) == 13:
		return "+" + digits
	// A bare number of mainland length that starts with 1 is read as a
	// mainland attempt even when it is malformed: that way the mobile-shape
	// check rejects it instead of waving it through as an international
	// number. Explicitly international numbers carry a "+" and never reach
	// this branch.
	case digits[0] == '1' && len(digits) >= 8 && len(digits) <= 11:
		return "+86" + digits
	}
	return "+" + digits
}

// IsValidPhone reports whether a number can receive a verification SMS.
// Mainland numbers are held to the mobile shape; every other number only has
// to be plausible E.164, because the vendor knows which international
// destinations it can reach.
func IsValidPhone(raw string) bool {
	value := NormalizePhone(raw)
	if value == "" || len(value) < 9 || len(value) > 16 || !strings.HasPrefix(value, "+") {
		return false
	}
	for _, r := range value[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	if strings.HasPrefix(value, "+86") {
		return isMainlandMobile(strings.TrimPrefix(value, "+86"))
	}
	return true
}

func isMainlandMobile(national string) bool {
	if len(national) != 11 || national[0] != '1' {
		return false
	}
	switch national[1] {
	case '3', '4', '5', '6', '7', '8', '9':
		return true
	}
	return false
}

func digitsOnly(value string) string {
	var builder strings.Builder
	for _, r := range value {
		if r >= '0' && r <= '9' {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
