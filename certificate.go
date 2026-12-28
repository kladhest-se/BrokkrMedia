package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"log"
	"math/big"
	"net"
	"os"
	"time"
)

func webCertificate() {
	for _, p := range []string{"web.key", "web.crt"} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			log.Fatal("Web certificate or key already exists")
		}
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(e)
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	check(e)
	host, e := os.Hostname()
	check(e)
	c := &x509.Certificate{SerialNumber: serial, DNSNames: []string{host, "localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	ips, _ := net.InterfaceAddrs()
	for _, addr := range ips {
		if ip, _, e := net.ParseCIDR(addr.String()); e == nil {
			c.IPAddresses = append(c.IPAddresses, ip)
		}
	}
	cert, e := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	check(e)
	private, e := x509.MarshalPKCS8PrivateKey(key)
	check(e)
	check(save("web.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})))
	check(save("web.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})))
}
