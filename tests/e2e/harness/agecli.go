//go:build e2e

package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os/exec"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
)

// AgeCLIEncryptor encrypts with the age command-line tool.
type AgeCLIEncryptor struct {
	binary string
}

// NewAgeCLIEncryptorArgs holds the inputs for NewAgeCLIEncryptor.
type NewAgeCLIEncryptorArgs struct {
	Binary string
}

// NewAgeCLIEncryptor builds an encryptor backed by the age CLI.
func NewAgeCLIEncryptor(args NewAgeCLIEncryptorArgs) *AgeCLIEncryptor {
	binary := args.Binary
	if binary == "" {
		binary = "age"
	}
	return &AgeCLIEncryptor{binary: binary}
}

// Encrypt starts age and returns the plaintext writer.
func (e *AgeCLIEncryptor) Encrypt(ctx context.Context, request definitions.EncryptRequest) (io.WriteCloser, error) {
	if request.Destination == nil {
		return nil, fmt.Errorf("age CLI: destination is required")
	}
	if len(request.Recipients) == 0 {
		return nil, fmt.Errorf("age CLI: at least one recipient is required")
	}
	if request.Algorithm != constants.EncryptionX25519 && request.Algorithm != constants.EncryptionMLKEM768X25519 {
		return nil, fmt.Errorf("age CLI: unsupported algorithm %q", request.Algorithm)
	}

	arguments := []string{"--encrypt"}
	for _, recipient := range request.Recipients {
		arguments = append(arguments, "--recipient", recipient)
	}
	command := exec.CommandContext(ctx, e.binary, arguments...)
	command.Stdout = request.Destination
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		return nil, err
	}

	return &ageCLIWriter{stdin: stdin, command: command, stderr: &stderr}, nil
}

// Fingerprints returns stable fingerprints for every recipient.
func (e *AgeCLIEncryptor) Fingerprints(request definitions.FingerprintRequest) ([]string, error) {
	fingerprints := make([]string, 0, len(request.Recipients))
	for _, recipient := range request.Recipients {
		sum := sha256.Sum256([]byte(recipient))
		fingerprints = append(fingerprints, hex.EncodeToString(sum[:8]))
	}
	return fingerprints, nil
}

type ageCLIWriter struct {
	stdin   io.WriteCloser
	command *exec.Cmd
	stderr  *bytes.Buffer
}

func (w *ageCLIWriter) Write(data []byte) (int, error) {
	return w.stdin.Write(data)
}

func (w *ageCLIWriter) Close() error {
	closeErr := w.stdin.Close()
	waitErr := w.command.Wait()
	if waitErr != nil {
		return fmt.Errorf("age CLI failed: %w: %s", waitErr, w.stderr.String())
	}
	return closeErr
}

// AgeDecryptArgs holds the inputs for AgeDecrypt.
type AgeDecryptArgs struct {
	Ciphertext []byte
	Identity   *Identity
}

// AgeDecrypt decrypts ciphertext with the age CLI.
func (e *Environment) AgeDecrypt(ctx context.Context, args AgeDecryptArgs) ([]byte, error) {
	if args.Identity == nil {
		return nil, fmt.Errorf("age CLI: identity is required")
	}
	command := exec.CommandContext(ctx, "age", "--decrypt", "--identity", args.Identity.File)
	command.Stdin = bytes.NewReader(args.Ciphertext)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("age CLI decrypt: %w: %s", err, stderr.String())
	}
	return stdout.Bytes(), nil
}
