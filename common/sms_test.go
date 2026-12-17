package common

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const usmsOKResponse = `{"Action":"SendUSMSMessageResponse","RetCode":0,"Message":"提交发送成功","SessionNo":"abc"}`

// captureUsms starts a fake gateway and points the live options at it. The
// options are process globals, so the test restores them when it ends.
func captureUsms(t *testing.T, response string) (method *string, form *url.Values) {
	t.Helper()
	seenMethod := ""
	seenForm := url.Values{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		seenForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(server.Close)

	oldEndpoint, oldPublic, oldPrivate := UsmsEndpoint, UsmsPublicKey, UsmsPrivateKey
	oldProject, oldTemplate, oldSig := UsmsProjectId, UsmsTemplateId, UsmsSigContent
	oldParams, oldTimeout := UsmsTemplateParams, UsmsTimeoutSeconds
	t.Cleanup(func() {
		UsmsEndpoint, UsmsPublicKey, UsmsPrivateKey = oldEndpoint, oldPublic, oldPrivate
		UsmsProjectId, UsmsTemplateId, UsmsSigContent = oldProject, oldTemplate, oldSig
		UsmsTemplateParams, UsmsTimeoutSeconds = oldParams, oldTimeout
	})

	UsmsEndpoint = server.URL
	UsmsPublicKey = "pk"
	UsmsPrivateKey = "sk"
	UsmsProjectId = "org-1"
	UsmsTemplateId = "UTA20210101xxxx"
	UsmsSigContent = "MedRouter"
	UsmsTemplateParams = "{code},{minutes}"
	UsmsTimeoutSeconds = 5

	return &seenMethod, &seenForm
}

// The wire format is whatever the vendor's SDK emits; this pins the parts we
// are responsible for — the documented phone shape, the template values, and
// that the signature is produced at all.
func TestSendSmsVerificationCodePostsDocumentedRequest(t *testing.T) {
	method, formPtr := captureUsms(t, usmsOKResponse)

	if err := SendSmsVerificationCode("+8613812345678", "123456"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if *method != http.MethodPost {
		t.Fatalf("method = %s, the SDK sends form-encoded POST", *method)
	}

	form := *formPtr
	for _, key := range []string{"Action", "PublicKey", "Signature", "ProjectId", "PhoneNumbers.0", "TemplateId", "TemplateParams.0", "SigContent"} {
		if form.Get(key) == "" {
			t.Fatalf("request is missing %q (got %v)", key, form)
		}
	}
	if form.Get("Action") != "SendUSMSMessage" {
		t.Fatalf("Action = %q", form.Get("Action"))
	}
	// The gateway documents "(86)13812345678"; a leading "+" is rejected.
	if got := form.Get("PhoneNumbers.0"); got != "(86)13812345678" {
		t.Fatalf("phone = %q", got)
	}
	if got := form.Get("TemplateParams.0"); got != "123456" {
		t.Fatalf("TemplateParams.0 = %q", got)
	}
	if got := form.Get("TemplateParams.1"); got != "10" {
		t.Fatalf("TemplateParams.1 = %q, want the validity window", got)
	}
	if got := form.Get("SigContent"); got != "MedRouter" {
		t.Fatalf("SigContent = %q", got)
	}
	// A 40-char hex string proves the SDK computed a UAPI signature.
	if len(form.Get("Signature")) != 40 {
		t.Fatalf("signature = %q, want 40 hex chars", form.Get("Signature"))
	}
}

// A one-variable template rejects a second parameter (RetCode 18003), and a
// primary account must not receive a blank ProjectId (RetCode 292).
func TestSendOmitsUnsetTemplateParamAndProjectId(t *testing.T) {
	_, formPtr := captureUsms(t, usmsOKResponse)

	UsmsProjectId = ""
	UsmsTemplateParams = "{code}"

	if err := SendSmsVerificationCode("+8613812345678", "123456"); err != nil {
		t.Fatalf("send: %v", err)
	}
	form := *formPtr
	if _, ok := form["ProjectId"]; ok {
		t.Fatalf("an empty ProjectId must not be sent, got %q", form.Get("ProjectId"))
	}
	if _, ok := form["TemplateParams.1"]; ok {
		t.Fatalf("a one-variable template must not receive TemplateParams.1, got %q", form.Get("TemplateParams.1"))
	}
}

// A rejected send must carry the vendor's RetCode so the log says why.
func TestSendSurfacesRetCode(t *testing.T) {
	captureUsms(t, `{"Action":"SendUSMSMessageResponse","RetCode":172,"Message":"User Not Exists"}`)

	err := SendSmsVerificationCode("+8613812345678", "123456")
	if err == nil {
		t.Fatal("a non-zero RetCode must fail even on HTTP 200")
	}
	if !strings.Contains(err.Error(), "172") || !strings.Contains(err.Error(), "User Not Exists") {
		t.Fatalf("error should carry code and message, got %v", err)
	}
}

func TestSendRefusesMissingCredentials(t *testing.T) {
	captureUsms(t, usmsOKResponse)
	UsmsPublicKey = ""

	if err := SendSmsVerificationCode("+8613812345678", "123456"); err == nil {
		t.Fatal("missing credentials must fail instead of pretending to send")
	}
}

// A value pasted from a console can carry a trailing newline; left in place it
// changes the signature while looking identical in the form.
func TestCurrentUsmsSettingsTrimsWhitespace(t *testing.T) {
	oldEndpoint, oldPublic, oldPrivate := UsmsEndpoint, UsmsPublicKey, UsmsPrivateKey
	oldTemplate, oldParams := UsmsTemplateId, UsmsTemplateParams
	t.Cleanup(func() {
		UsmsEndpoint, UsmsPublicKey, UsmsPrivateKey = oldEndpoint, oldPublic, oldPrivate
		UsmsTemplateId, UsmsTemplateParams = oldTemplate, oldParams
	})

	UsmsEndpoint = "https://api.usuanova.com/\n"
	UsmsPublicKey = " pk \n"
	UsmsPrivateKey = "sk\n"
	UsmsTemplateId = "UTA1\n"
	UsmsTemplateParams = " {code} , {minutes} "

	settings := CurrentUsmsSettings()
	if settings.Endpoint != "https://api.usuanova.com/" || settings.PublicKey != "pk" || settings.PrivateKey != "sk" || settings.TemplateID != "UTA1" {
		t.Fatalf("settings were not trimmed: %+v", settings)
	}
	if len(settings.TemplateParams) != 2 || settings.TemplateParams[1] != "{minutes}" {
		t.Fatalf("template params = %v", settings.TemplateParams)
	}
}

func TestSplitTemplateParamsFallsBackToCode(t *testing.T) {
	if got := SplitTemplateParams(""); len(got) != 1 || got[0] != "{code}" {
		t.Fatalf("empty spec = %v, want [{code}]", got)
	}
}

func TestRenderTemplateParams(t *testing.T) {
	got := RenderTemplateParams([]string{"{code}", "{minutes}", "MedRouter"}, "654321", 10)
	want := []string{"654321", "10", "MedRouter"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestGatewayPhone(t *testing.T) {
	cases := map[string]string{
		"+8613812345678":  "(86)13812345678",
		"(86)13812345678": "(86)13812345678",
		"008613812345678": "(86)13812345678",
		"+14155552671":    "(1)4155552671",
		"+85291234567":    "(852)91234567",
		"+886912345678":   "(886)912345678",
		"13812345678":     "13812345678",
	}
	for input, want := range cases {
		if got := GatewayPhone(input); got != want {
			t.Errorf("GatewayPhone(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizePhone(t *testing.T) {
	cases := map[string]string{
		"13812345678":       "+8613812345678",
		"(86)13812345678":   "+8613812345678",
		"008613812345678":   "+8613812345678",
		"+86 138 1234 5678": "+8613812345678",
		"8613812345678":     "+8613812345678",
		"+1 (415) 555-2671": "+14155552671",
		"":                  "",
	}
	for input, want := range cases {
		if got := NormalizePhone(input); got != want {
			t.Errorf("NormalizePhone(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIsValidPhone(t *testing.T) {
	valid := []string{"13812345678", "+8613812345678", "+14155552671", "19900001111"}
	for _, input := range valid {
		if !IsValidPhone(input) {
			t.Errorf("IsValidPhone(%q) should be true", input)
		}
	}

	invalid := []string{"", "12345", "12812345678", "1381234567", "abcdefghijk", "+86", "861381234567X"}
	for _, input := range invalid {
		if IsValidPhone(input) {
			t.Errorf("IsValidPhone(%q) should be false", input)
		}
	}
}
