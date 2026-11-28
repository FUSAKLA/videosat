// Package tlsutil makes the self-signed certificate that lets the server speak https without a certificate from an authority. Browsers
// do not trust it by themselves: the owner trusts it once on every device (see the README).
package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	validity  = 825 * 24 * time.Hour // what browsers still take for a certificate that is trusted by hand
	renewIn   = 30 * 24 * time.Hour  // a certificate that expires sooner is made again
	certName  = "cert.pem"
	keyName   = "key.pem"
	orgName   = "Videosat (self-signed)"
	maxSANLen = 64
)

// Hosts turns the list typed by the owner (names and addresses separated by commas or spaces) into the clean one; with nothing typed
// it is the name of the machine, localhost and the addresses of the machine in the networks it is in.
func Hosts(typed string) []string {
	var out []string
	add := func(h string) {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" && len(h) <= 253 && !slices.Contains(out, h) && len(out) < maxSANLen {
			out = append(out, h)
		}
	}
	for _, h := range strings.FieldsFunc(typed, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		add(h)
	}
	if len(out) > 0 {
		return out
	}
	if name, err := os.Hostname(); err == nil {
		add(name)
	}
	add("localhost")
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.IsGlobalUnicast() {
				add(ipn.IP.String())
			}
		}
	}
	add("127.0.0.1")
	return out
}

// Ensure makes sure that dir holds a self-signed certificate and its key for the hosts that is valid for some time, and makes it when
// it is missing, near its end or for other hosts. It returns the paths of the files and the SHA-256 fingerprint of the certificate.
func Ensure(dir string, hosts []string) (certFile, keyFile, fingerprint string, err error) {
	certFile, keyFile = filepath.Join(dir, certName), filepath.Join(dir, keyName)
	if fp, ok := current(certFile, keyFile, hosts); ok {
		return certFile, keyFile, fp, nil
	}
	return Make(dir, hosts)
}

// Make makes a new certificate and key for the hosts in dir (also when there is one that would do).
func Make(dir string, hosts []string) (certFile, keyFile, fingerprint string, err error) {
	certFile, keyFile = filepath.Join(dir, certName), filepath.Join(dir, keyName)
	if len(hosts) == 0 {
		return "", "", "", errors.New("no name or address for the certificate")
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", "", "", err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	if err != nil {
		return "", "", "", err
	}
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{Organization: []string{orgName}, CommonName: hosts[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(validity),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// a CA certificate with its own name: a phone installs it as a trusted authority, which is the way to trust one self-signed certificate
		IsCA: true, BasicConstraintsValid: true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return "", "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", "", err
	}
	if err = writeFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return "", "", "", err
	}
	if err = writeFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return "", "", "", err
	}
	sum := sha256.Sum256(der)
	return certFile, keyFile, hex.EncodeToString(sum[:]), nil
}

// current says whether the files are a usable certificate for the hosts that does not expire soon (and returns its fingerprint).
func current(certFile, keyFile string, hosts []string) (string, bool) {
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil || len(pair.Certificate) == 0 {
		return "", false
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || time.Until(cert.NotAfter) < renewIn {
		return "", false
	}
	want := map[string]bool{}
	for _, h := range hosts {
		want[h] = true
	}
	have := map[string]bool{}
	for _, n := range cert.DNSNames {
		have[n] = true
	}
	for _, ip := range cert.IPAddresses {
		have[ip.String()] = true
	}
	for h := range want {
		ip := net.ParseIP(h)
		if ip != nil {
			h = ip.String()
		}
		if !have[h] {
			return "", false
		}
	}
	sum := sha256.Sum256(pair.Certificate[0])
	return hex.EncodeToString(sum[:]), true
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Info describes a certificate file for the page of the settings.
type Info struct {
	Fingerprint string
	NotAfter    time.Time
	Hosts       []string
}

// Describe reads the certificate in the directory (ok = false when there is none).
func Describe(dir string) (Info, bool) {
	b, err := os.ReadFile(filepath.Join(dir, certName))
	if err != nil {
		return Info{}, false
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return Info{}, false
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return Info{}, false
	}
	sum := sha256.Sum256(blk.Bytes)
	info := Info{Fingerprint: hex.EncodeToString(sum[:]), NotAfter: cert.NotAfter, Hosts: slices.Clone(cert.DNSNames)}
	for _, ip := range cert.IPAddresses {
		info.Hosts = append(info.Hosts, ip.String())
	}
	return info, true
}

// Reloader gives the server the certificate from the files and reads them again when they change, so a new certificate is in use
// without a restart.
func Reloader(certFile, keyFile string) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	var mu sync.Mutex
	var cached *tls.Certificate
	var stamp time.Time
	return func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		mu.Lock()
		defer mu.Unlock()
		st, err := os.Stat(certFile)
		if err != nil {
			return nil, err
		}
		if cached == nil || !st.ModTime().Equal(stamp) {
			pair, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return nil, err
			}
			cached, stamp = &pair, st.ModTime()
		}
		return cached, nil
	}
}
