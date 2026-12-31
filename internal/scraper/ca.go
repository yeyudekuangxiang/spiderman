package scraper

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// caCommonName 自建 CA 的 CN,用于信任库里的查找与删除,取一个独特名字避免冲突。
const caCommonName = "Spiderman Local CA"

func caDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "spiderman"), nil
}

// ensureSecureDir 建目录并确保权限是 0700。里面放着 CA 私钥和带 webhook 密钥的规则,
// 不能让同机其他用户翻到。对早期版本用 0755 建出来的目录,这里会一并收紧。
func ensureSecureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(dir); err == nil && st.Mode().Perm() != 0o700 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// CAPaths 返回 CA 证书与私钥的文件路径。
func CAPaths() (certPath, keyPath string, err error) {
	dir, err := caDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(dir, "rootCA.pem"), filepath.Join(dir, "rootCA-key.pem"), nil
}

// LoadOrCreateCA 加载已持久化的 CA;不存在则生成并落盘。CA 固定不变,这样装进
// 信任库一次之后,重启/重装都沿用同一个,无需反复信任。返回 CA 与证书文件路径。
func LoadOrCreateCA() (tls.Certificate, string, error) {
	certPath, keyPath, err := CAPaths()
	if err != nil {
		return tls.Certificate{}, "", err
	}
	// 每次启动都确保目录权限正确(含早期版本建出来的 0755 目录)。
	if err := ensureSecureDir(filepath.Dir(certPath)); err != nil {
		return tls.Certificate{}, "", err
	}
	if fileExists(certPath) && fileExists(keyPath) {
		ca, err := loadCA(certPath, keyPath)
		return ca, certPath, err
	}
	ca, err := generateAndPersistCA(certPath, keyPath)
	return ca, certPath, err
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func loadCA(certPath, keyPath string) (tls.Certificate, error) {
	ca, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("加载 CA 失败: %w", err)
	}
	if ca.Leaf, err = x509.ParseCertificate(ca.Certificate[0]); err != nil {
		return tls.Certificate{}, fmt.Errorf("解析 CA 证书失败: %w", err)
	}
	return ca, nil
}

// newCAPEM 在内存里生成一对 CA 证书/私钥的 PEM。
func newCAPEM() (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	skid := sha1.Sum(pubDER)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: caCommonName, Organization: []string{"Spiderman"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		SubjectKeyId:          skid[:],
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func keyPairWithLeaf(certPEM, keyPEM []byte) (tls.Certificate, error) {
	ca, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	if ca.Leaf, err = x509.ParseCertificate(ca.Certificate[0]); err != nil {
		return tls.Certificate{}, err
	}
	return ca, nil
}

func generateAndPersistCA(certPath, keyPath string) (tls.Certificate, error) {
	certPEM, keyPEM, err := newCAPEM()
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := ensureSecureDir(filepath.Dir(certPath)); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	return keyPairWithLeaf(certPEM, keyPEM)
}

// GenerateCA 生成一个一次性(不落盘)的 CA,主要给测试用。
func GenerateCA() (tls.Certificate, error) {
	certPEM, keyPEM, err := newCAPEM()
	if err != nil {
		return tls.Certificate{}, err
	}
	return keyPairWithLeaf(certPEM, keyPEM)
}
