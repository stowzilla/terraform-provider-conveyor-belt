package resources

import (
	"regexp"
	"strings"
	"testing"

	"terraform-provider-conveyor-belt/internal/utils"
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

func TestCorsOriginOverrideTemplateUnchangedForLiteralOnlyConfigs(t *testing.T) {
	// Byte-for-byte what 0.0.20-0.0.24 rendered, so apps without a wildcard
	// see no OPTIONS drift on upgrade.
	cfg := &DispatcherConfig{FrontendUrls: []string{"https://app.example.com", "https://admin.example.com"}}
	want := "#set($origin = $input.params().header.get('Origin'))\n" +
		"#set($allowed = ['https://app.example.com', 'https://admin.example.com'])\n" +
		"#if($origin && $allowed.contains($origin))\n" +
		"#set($context.responseOverride.header.Access-Control-Allow-Origin = $origin)\n" +
		"#end\n{}"
	if got := corsOriginOverrideTemplate(cfg); got != want {
		t.Errorf("literal-only template =\n%s\nwant\n%s", got, want)
	}
}

func TestGatewayHashTracksWildcardCors(t *testing.T) {
	routes := []utils.Route{{Gateway: "api", Verb: "GET", Path: "/things"}}
	hash := func(urls ...string) string {
		hashes, err := calculateAllGatewayHashes(routes, gatewayHashInputs{FrontendUrls: urls})
		if err != nil {
			t.Fatal(err)
		}
		return hashes["api"]
	}

	// Literal-only configs keep hashing on the sorted URL list alone, so order
	// does not matter and upgrading the provider redeploys nothing.
	if hash("https://a.example.com", "https://b.example.com") != hash("https://b.example.com", "https://a.example.com") {
		t.Error("literal-only hash should not depend on URL order")
	}

	// With a wildcard the fallback origin is part of the hash: reordering the
	// literal URLs changes the fallback and must redeploy the gateway.
	if hash("https://*.example.com", "https://example.com", "https://www.example.com") ==
		hash("https://*.example.com", "https://www.example.com", "https://example.com") {
		t.Error("changing the fallback origin should change the gateway hash")
	}

	// And the wildcard fingerprint differs from the plain sorted-URL one, so
	// gateways deployed by an older provider pick up the new OPTIONS template.
	sorted := `["https://*.example.com","https://example.com"]`
	legacy, err := calculateGatewayHash(routes, sorted)
	if err != nil {
		t.Fatal(err)
	}
	if hash("https://*.example.com", "https://example.com") == legacy {
		t.Error("wildcard config should not hash like the pre-wildcard provider")
	}
}
