package service

import (
	"testing"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

func TestIsBrowserRedirectSSOProviderExcludesLDAP(t *testing.T) {
	if isBrowserRedirectSSOProvider(string(biz.SSOTypeLDAP)) {
		t.Fatalf("LDAP must not be exposed as a browser redirect login provider")
	}
	if isBrowserRedirectSSOProvider("unknown") {
		t.Fatalf("unknown provider types must not be exposed as browser redirect login providers")
	}
	for _, providerType := range []string{
		string(biz.SSOTypeOAuth1),
		string(biz.SSOTypeOAuth2),
		string(biz.SSOTypeOIDC),
		string(biz.SSOTypeSAML1),
		string(biz.SSOTypeSAML2),
	} {
		if !isBrowserRedirectSSOProvider(providerType) {
			t.Fatalf("%s should be exposed as a browser redirect login provider", providerType)
		}
	}
}
