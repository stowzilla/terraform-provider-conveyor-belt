package resources

import (
	"regexp"
	"strings"
	"testing"
)

func TestGetCORSOriginForConfigSkipsWildcards(t *testing.T) {
	cases := []struct {
		urls []string
		want string
	}{
		{nil, "http://localhost:3000"},
		{[]string{"https://app.example.com"}, "https://app.example.com"},
		{[]string{"https://*.example.com", "https://example.com"}, "https://example.com"},
		{[]string{"https://*.dev.example.com", "https://dev.example.com", "http://localhost:3000"}, "https://dev.example.com"},
		{[]string{"https://*.example.com"}, "https://*.example.com"},
	}
	for _, c := range cases {
		got := GetCORSOriginForConfig(&DispatcherConfig{FrontendUrls: c.urls})
		if got != c.want {
			t.Errorf("GetCORSOriginForConfig(%v) = %q, want %q", c.urls, got, c.want)
		}
	}
}

func TestCorsOriginPatternMatchesSubdomainsOnly(t *testing.T) {
	// Go's RE2 and Java's regex agree on this subset (anchors, classes, groups).
	re := regexp.MustCompile(corsOriginPattern("https://*.example.com"))
	for _, origin := range []string{"https://a.example.com", "https://my-event.example.com", "https://a.b.example.com"} {
		if !re.MatchString(origin) {
			t.Errorf("pattern should match %q", origin)
		}
	}
	for _, origin := range []string{
		"https://example.com",
		"http://a.example.com",
		"https://evilexample.com",
		"https://a.example.com.evil.com",
		"https://a.exampleXcom",
		"https://evil.com/.example.com",
		"https://a.example.com:8443",
	} {
		if re.MatchString(origin) {
			t.Errorf("pattern should not match %q", origin)
		}
	}
}

func TestCorsOriginOverrideTemplate(t *testing.T) {
	single := &DispatcherConfig{FrontendUrls: []string{"https://app.example.com"}}
	if got := corsOriginOverrideTemplate(single); got != "{}" {
		t.Errorf("single literal URL: template = %q, want {}", got)
	}

	onlyWildcard := &DispatcherConfig{FrontendUrls: []string{"https://*.example.com"}}
	tpl := corsOriginOverrideTemplate(onlyWildcard)
	if strings.Contains(tpl, "$allowed") {
		t.Errorf("no literal URLs, template should not reference $allowed:\n%s", tpl)
	}
	if !strings.Contains(tpl, `$origin.matches('^https://[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.example\.com$')`) {
		t.Errorf("wildcard template missing pattern match:\n%s", tpl)
	}

	mixed := &DispatcherConfig{FrontendUrls: []string{"https://*.example.com", "https://example.com"}}
	tpl = corsOriginOverrideTemplate(mixed)
	want := "#set($origin = $input.params().header.get('Origin'))\n" +
		"#set($allowed = ['https://example.com'])\n" +
		`#if($origin && ($allowed.contains($origin) || $origin.matches('^https://[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.example\.com$')))` + "\n" +
		"#set($context.responseOverride.header.Access-Control-Allow-Origin = $origin)\n" +
		"#end\n{}"
	if tpl != want {
		t.Errorf("mixed template =\n%s\nwant\n%s", tpl, want)
	}
}

func TestCorsGatewayResponseOriginEchoesForWildcard(t *testing.T) {
	if got := corsGatewayResponseOrigin(&DispatcherConfig{FrontendUrls: []string{"https://*.example.com"}}); got != "method.request.header.Origin" {
		t.Errorf("single wildcard: got %q, want method.request.header.Origin", got)
	}
	if got := corsGatewayResponseOrigin(&DispatcherConfig{FrontendUrls: []string{"https://app.example.com"}}); got != "'https://app.example.com'" {
		t.Errorf("single literal: got %q", got)
	}
}
