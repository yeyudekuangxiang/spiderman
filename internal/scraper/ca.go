package scraper

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// LoadCA 取得一个可用于 MITM 动态签证书的 CA:
//   - certPath/keyPath 都非空时,直接用这对文件
//   - 否则用 mkcert 的根 CA(mkcert -CAROOT 目录下的 rootCA.pem / rootCA-key.pem)
//
// 返回 CA、实际使用的证书路径。都不可用时返回错误,调用方可退回 GenerateCA 自建。
func LoadCA(certPath, keyPath string) (tls.Certificate, string, error) {
	if certPath != "" && keyPath != "" {
		ca, err := caFromFiles(certPath, keyPath)
		return ca, certPath, err
	}
	root, err := mkcertCAROOT()
	if err != nil {
		return tls.Certificate{}, "", err
	}
	c := filepath.Join(root, "rootCA.pem")
	k := filepath.Join(root, "rootCA-key.pem")
	ca, err := caFromFiles(c, k)
	return ca, c, err
}

func caFromFiles(certPath, keyPath string) (tls.Certificate, error) {
	ca, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("加载 CA 失败: %w", err)
	}
	if ca.Leaf, err = x509.ParseCertificate(ca.Certificate[0]); err != nil {
		return tls.Certificate{}, fmt.Errorf("解析 CA 证书失败: %w", err)
	}
	return ca, nil
}

// mkcertCAROOT 运行 `mkcert -CAROOT` 得到根证书目录。
func mkcertCAROOT() (string, error) {
	bin, err := exec.LookPath("mkcert")
	if err != nil {
		return "", fmt.Errorf("未找到 mkcert,可先安装(mac: brew install mkcert): %w", err)
	}
	out, err := exec.Command(bin, "-CAROOT").Output()
	if err != nil {
		return "", fmt.Errorf("运行 mkcert -CAROOT 失败: %w", err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", fmt.Errorf("mkcert -CAROOT 返回空")
	}
	return root, nil
}

// EnsureMkcertInstalled 运行 `mkcert -install`,把本地 CA 装进系统信任库。
func EnsureMkcertInstalled() error {
	bin, err := exec.LookPath("mkcert")
	if err != nil {
		return fmt.Errorf("未找到 mkcert: %w", err)
	}
	if out, err := exec.Command(bin, "-install").CombinedOutput(); err != nil {
		return fmt.Errorf("mkcert -install 失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// GenerateCA 生成一个自签 CA(用于测试,或没装 mkcert 时兜底)。
// 自建的 CA 不在任何系统信任库里,真实抓包仍建议用 mkcert。
func GenerateCA() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: "spiderman local CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	ca, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	if ca.Leaf, err = x509.ParseCertificate(ca.Certificate[0]); err != nil {
		return tls.Certificate{}, err
	}
	return ca, nil
}
