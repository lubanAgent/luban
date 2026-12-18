package mysql

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"os"
	"regexp"
	"strings"
)

var validKey = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$")

func token() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
func addMember(db *gorm.DB, name, role, secret string) error {
	return db.Table("tblLubanMember").Create(map[string]any{"login_name": name, "role_code": role, "token_digest": tokenDigest(secret)}).Error
}

func tokenDigest(secret string) string {
	hash := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(hash[:])
}
func Bootstrap(db *gorm.DB, path, secret string) error {
	var count int64
	if err := db.Table("tblLubanMember").Where("role_code = ?", "admin").Count(&count).Error; err != nil || count > 0 {
		return err
	}
	if secret == "" {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			secret, err = token()
			if err != nil {
				return err
			}
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			_, err = f.WriteString(secret + "\n")
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		} else if err != nil {
			return err
		} else {
			secret = strings.TrimSpace(string(b))
		}
	}
	if len(secret) < 32 {
		return fmt.Errorf("initial admin token must be at least 32 characters")
	}
	return addMember(db, "admin", "admin", secret)
}
func Authenticate(db *gorm.DB, secret string) (Member, error) {
	var m Member
	err := db.Table("tblLubanMember").Where("token_digest = ? AND enabled = 1", tokenDigest(secret)).Take(&m).Error
	return m, err
}
