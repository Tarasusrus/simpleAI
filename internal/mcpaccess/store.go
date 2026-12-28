// Package mcpaccess manages the people allowed to use the public MCP entry.
package mcpaccess

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
)

const (
	iterations  = 600000
	peopleLimit = 8192
)

var loginPattern = regexp.MustCompile(`^[a-z0-9-]{2,32}$`)

type Person struct {
	ID           string    `json:"id"`
	Login        string    `json:"login"`
	PasswordHash string    `json:"password_hash"`
	CreatedAt    time.Time `json:"created_at"`
}

type Store struct{ Dir string }

func DirFromEnv() string {
	if dir := strings.TrimSpace(os.Getenv("MCP_PUBLIC_DIR")); dir != "" {
		return dir
	}
	return "data/mcp-public"
}

func NormalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

func passwordKey(password string, salt []byte) ([]byte, error) {
	password = strings.NewReplacer("-", "", " ", "").Replace(strings.ToLower(password))
	return pbkdf2.Key(sha256.New, password, salt, iterations, 32)
}

func decodeHash(hash string) (salt, key []byte, valid bool) {
	parts := strings.Split(hash, ":")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" || parts[1] != "600000" {
		return nil, nil, false
	}
	salt, errSalt := hex.DecodeString(parts[2])
	key, errKey := hex.DecodeString(parts[3])
	return salt, key, errSalt == nil && len(salt) >= 16 && len(salt) <= 64 && errKey == nil && len(key) == 32
}

// Matches also performs the password derivation for an unknown login.
func (p Person) Matches(password string) bool {
	salt, expected, valid := decodeHash(p.PasswordHash)
	if !valid {
		salt, expected = make([]byte, 16), make([]byte, 32)
	}
	key, err := passwordKey(password, salt)
	return err == nil && subtle.ConstantTimeCompare(key, expected) == 1 && valid
}

func (s Store) List() ([]Person, error) {
	if err := CheckDir(s.Dir); err != nil {
		return nil, err
	}
	return s.read()
}

func (s Store) read() ([]Person, error) {
	var people []Person
	if err := ReadJSON(filepath.Join(s.Dir, "users.json"), peopleLimit, &people); err != nil {
		return nil, err
	}
	if people == nil || len(people) > 2 {
		return nil, errors.New("invalid people file")
	}
	for i, p := range people {
		id, err := uuid.Parse(p.ID)
		_, _, validHash := decodeHash(p.PasswordHash)
		if err != nil || id == uuid.Nil || id.String() != p.ID || !loginPattern.MatchString(p.Login) || p.CreatedAt.IsZero() || !validHash ||
			(i > 0 && (people[0].Login == p.Login || people[0].ID == p.ID)) {
			return nil, errors.New("invalid person in people file")
		}
	}
	return people, nil
}

func (s Store) Add(login string) (string, error) {
	login = NormalizeLogin(login)
	if !loginPattern.MatchString(login) {
		return "", errors.New("login must contain 2–32 lowercase letters, digits or hyphens")
	}
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return "", err
	}
	var password string
	err := s.update(true, func(people []Person) ([]Person, error) {
		for _, p := range people {
			if p.Login == login {
				return nil, errors.New("login already exists")
			}
		}
		if len(people) >= 2 {
			return nil, errors.New("only two logins are allowed")
		}
		const alphabet = "23456789abcdefghijkmnpqrstuvwxyz"
		var chars, salt [16]byte
		rand.Read(chars[:])
		rand.Read(salt[:])
		for i, char := range chars {
			chars[i] = alphabet[char&31]
		}
		password = fmt.Sprintf("%s-%s-%s-%s", chars[:4], chars[4:8], chars[8:12], chars[12:])
		key, err := passwordKey(password, salt[:])
		if err != nil {
			return nil, err
		}
		return append(people, Person{
			ID: uuid.NewString(), Login: login, CreatedAt: time.Now().UTC(),
			PasswordHash: fmt.Sprintf("pbkdf2-sha256:%d:%x:%x", iterations, salt, key),
		}), nil
	})
	if err != nil {
		return "", err
	}
	return password, nil
}

func (s Store) Revoke(login string) error {
	login = NormalizeLogin(login)
	return s.update(false, func(people []Person) ([]Person, error) {
		for i, p := range people {
			if p.Login == login {
				return append(people[:i], people[i+1:]...), nil
			}
		}
		return nil, errors.New("login does not exist")
	})
}

func (s Store) update(create bool, change func([]Person) ([]Person, error)) error {
	if err := CheckDir(s.Dir); err != nil {
		return err
	}
	dir, err := os.Open(s.Dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Serialize CLI changes while readers continue to use the previous complete file.
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	people, err := s.read()
	if create && errors.Is(err, os.ErrNotExist) {
		people, err = []Person{}, nil
	}
	if err != nil {
		return err
	}
	people, err = change(people)
	if err != nil {
		return err
	}
	return WriteJSON(s.Dir, "users.json", peopleLimit, people)
}

func CheckDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return errors.New("MCP access directory must be a directory writable only by its owner")
	}
	return nil
}

func ReadJSON(path string, limit int64, dst any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return errors.New("unsafe or oversized MCP access file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit || json.Unmarshal(data, dst) != nil {
		return errors.New("cannot read MCP access JSON")
	}
	return nil
}

func WriteJSON(dir, name string, limit int64, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return errors.New("MCP access file limit reached")
	}
	f, err := os.CreateTemp(dir, ".mcp-access-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	// The rename has committed. Keep the in-memory state in step with it even
	// if the filesystem does not support syncing directory entries.
	_ = parent.Sync()
	return nil
}
