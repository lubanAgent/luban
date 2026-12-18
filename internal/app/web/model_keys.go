package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func (p *Platform) prepareGateway(d *store.Definition, key string) error {
	d.BaseURL = strings.TrimRight(strings.TrimSpace(d.BaseURL), "/")
	if d.BaseURL == "" && key == "" {
		return nil
	}
	u, err := url.Parse(d.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return store.Invalid("请填写完整的模型网关地址")
	}
	if key == "" {
		return nil
	}
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 8192 || strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return store.Invalid("API Key 必须是单行文本")
	}
	aead, err := p.modelCipher(true)
	if err != nil {
		return errors.New("无法初始化模型凭据存储")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	d.ModelKeyCipher = base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(key), []byte(d.BaseURL)))
	return nil
}

func (p *Platform) modelCipher(create bool) (cipher.AEAD, error) {
	raw := p.ModelMasterKey
	if len(raw) == 0 {
		var err error
		raw, err = p.readModelKeyFile(create)
		if err != nil {
			return nil, err
		}
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Publish a fully written key atomically when multiple requests save their first credential.
func (p *Platform) readModelKeyFile(create bool) ([]byte, error) {
	path := p.ModelKeyPath
	if !filepath.IsAbs(path) {
		return nil, errors.New("missing model key path")
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) && create {
		fresh := make([]byte, 32)
		if _, err = rand.Read(fresh); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(filepath.Dir(path), ".luban-key-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(fresh)
		if err == nil {
			err = f.Sync()
		}
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		if err = os.Link(f.Name(), path); err != nil && !os.IsExist(err) {
			return nil, err
		}
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	}
	return raw, err
}

func (p *Platform) modelKey(d store.Definition) (string, error) {
	if d.ModelKeyCipher == "" {
		return "", store.Invalid("请先在智能体编辑页填写模型网关和 API Key")
	}
	aead, err := p.modelCipher(false)
	if err != nil {
		return "", store.Invalid("无法读取此实例的模型凭据主密钥")
	}
	data, err := base64.StdEncoding.DecodeString(d.ModelKeyCipher)
	if err != nil || len(data) < aead.NonceSize() {
		return "", store.Invalid("模型凭据无效，请重新录入")
	}
	n := aead.NonceSize()
	plain, err := aead.Open(nil, data[:n], data[n:], []byte(d.BaseURL))
	if err != nil {
		return "", store.Invalid("模型凭据无法解密，请核对部署主密钥")
	}
	return string(plain), nil
}
