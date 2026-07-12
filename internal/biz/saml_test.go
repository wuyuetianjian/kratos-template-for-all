package biz

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestBuildSAMLIDPMetadataAcceptsLegacySSOURL(t *testing.T) {
	metadata, err := buildSAMLIDPMetadata(map[string]string{
		"entity_id":       "http://idp.example.com/metadata",
		"sso_url":         "http://idp.example.com/sso",
		"idp_certificate": testSAMLCert(t),
	})
	if err != nil {
		t.Fatalf("buildSAMLIDPMetadata() error = %v", err)
	}
	if got := metadata.IDPSSODescriptors[0].SingleSignOnServices[0].Location; got != "http://idp.example.com/sso" {
		t.Fatalf("SingleSignOnServices[0].Location = %q, want legacy sso_url", got)
	}
}

func TestBuildSAMLIDPMetadataRequiresSSOURL(t *testing.T) {
	_, err := buildSAMLIDPMetadata(map[string]string{
		"idp_certificate": testSAMLCert(t),
	})
	if err == nil || !strings.Contains(err.Error(), "idp_sso_url is required") {
		t.Fatalf("buildSAMLIDPMetadata() error = %v, want idp_sso_url required", err)
	}
}

func testSAMLCert(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{Organization: []string{"Test IdP"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
