package database

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const (
	// scramIterations is the iteration count of PostgreSQL's own verifiers.
	scramIterations = 4096
	// scramSaltSize is the salt size of PostgreSQL's own verifiers.
	scramSaltSize = 16
)

// SetPassword gives the role user the password of the file at passwordFile,
// through db. The statement holds only a SCRAM-SHA-256 verifier, which
// PostgreSQL stores as it is, so the password itself never reaches the server
// or its log. Every error names passwordFile or user, never the password.
func SetPassword(ctx context.Context, db *sql.DB, user, passwordFile string) error {
	password, err := readPassword(passwordFile)
	if err != nil {
		return err
	}
	statement, err := setPasswordStatement(user, password)
	var charErr *passwordCharacterError
	if errors.As(err, &charErr) {
		return fmt.Errorf("password file %s: %w", passwordFile, err)
	}
	if err != nil {
		return fmt.Errorf("compute the verifier of the password of %s: %w", user, err)
	}
	if _, err := db.ExecContext(ctx, statement); err != nil {
		return fmt.Errorf("set the password of %s: %w", user, err)
	}
	return nil
}

// setPasswordStatement returns the ALTER ROLE statement that gives user the
// password, with a new random salt. ALTER ROLE takes no parameter, so the
// verifier is a literal. The verifier holds only base64 characters, "$", and
// ":", so the literal needs no escape.
func setPasswordStatement(user, password string) (string, error) {
	salt := make([]byte, scramSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	verifier, err := scramVerifier(password, salt, scramIterations)
	if err != nil {
		return "", err
	}
	return "ALTER ROLE " + pgx.Identifier{user}.Sanitize() + " PASSWORD '" + verifier + "'", nil
}

// scramVerifier returns the SCRAM-SHA-256 verifier of password in the form
// that PostgreSQL stores in pg_authid (RFC 5802 and RFC 7677):
//
//	SCRAM-SHA-256$<iterations>:<salt>$<StoredKey>:<ServerKey>
//
// PostgreSQL normalizes a password with SASLprep, which leaves an ASCII
// password as it is. The verifier accepts only printable ASCII, so that it
// never differs from the one that PostgreSQL computes.
func scramVerifier(password string, salt []byte, iterations int) (string, error) {
	for i := 0; i < len(password); i++ {
		if password[i] < 0x20 || password[i] > 0x7e {
			// The position, not the character, so that the error holds no part
			// of the password.
			return "", &passwordCharacterError{position: i}
		}
	}
	if password == "" {
		return "", errors.New("the password is empty")
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	b64 := base64.StdEncoding.EncodeToString
	return "SCRAM-SHA-256$" + strconv.Itoa(iterations) + ":" + b64(salt) + "$" + b64(storedKey[:]) + ":" + b64(serverKey), nil
}

// passwordCharacterError means that the password holds a character other
// than printable ASCII. It is a problem of the password file.
type passwordCharacterError struct {
	// position is the byte position of the character.
	position int
}

func (e *passwordCharacterError) Error() string {
	return fmt.Sprintf("the password holds a character other than printable ASCII at byte %d", e.position)
}

func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}
