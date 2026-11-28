package tlsutil

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureMakesACertificateForTheHostsAndKeepsItWhileItFits(t *testing.T) {
	dir := t.TempDir()
	hosts := []string{"videosat.example.lan", "192.168.1.50", "localhost"}
	cert, key, fp, err := Ensure(dir, hosts)
	require.NoError(t, err)
	assert.Len(t, fp, 64)
	st, err := os.Stat(key)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), "the key is readable only by the owner")

	pair, err := tls.LoadX509KeyPair(cert, key)
	require.NoError(t, err, "the files are a pair the server can load")
	parsed, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	assert.NoError(t, parsed.VerifyHostname("videosat.example.lan"))
	assert.NoError(t, parsed.VerifyHostname("192.168.1.50"), "also the address of the machine")
	assert.Error(t, parsed.VerifyHostname("jiny.example.org"))
	assert.True(t, parsed.IsCA, "a phone can install it as a trusted authority")

	_, _, fp2, err := Ensure(dir, hosts)
	require.NoError(t, err)
	assert.Equal(t, fp, fp2, "the same certificate while it fits")

	_, _, fp3, err := Ensure(dir, append(hosts, "dalsi.local"))
	require.NoError(t, err)
	assert.NotEqual(t, fp, fp3, "a new name needs a new certificate")
}

func TestHostsKeepsWhatWasTypedOrFindsTheMachine(t *testing.T) {
	assert.Equal(t, []string{"a.cz", "10.0.0.1"}, Hosts(" A.cz, 10.0.0.1 ,a.cz"))
	got := Hosts("")
	assert.Contains(t, got, "localhost")
	assert.Contains(t, got, "127.0.0.1")
}
