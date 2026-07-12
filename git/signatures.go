package git

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/aymanbagabas/git-module"
)

// SignatureInfo classifies one commit's signature as git reports it.
type SignatureInfo struct {
	// Present is true when the commit carries any signature at all.
	Present bool
	// Verified is true when git validated the signature against the
	// allowed-signers file (SSH signatures by a listed key).
	Verified bool
	// Fingerprint is the signing key's fingerprint (SHA256:… for SSH keys),
	// when git could extract one.
	Fingerprint string
}

// CommitSignatures verifies the signatures of the given commits in a single
// git invocation, using allowedSignersPath as the SSH allowed-signers file.
// The result maps commit SHA → SignatureInfo; unsigned commits are included
// with Present=false.
func (r *Repository) CommitSignatures(allowedSignersPath string, shas []string) (map[string]SignatureInfo, error) {
	out := make(map[string]SignatureInfo, len(shas))
	if len(shas) == 0 {
		return out, nil
	}

	// %G? status letters: G good; B bad; U good-untrusted; X expired;
	// Y expired key; R revoked; E cannot check (unknown key / no keyring);
	// N no signature. Fields are separated by an explicit unit separator so
	// nothing collides with format characters.
	args := []string{"log", "--no-walk=unsorted", "--format=%H%x1f%G?%x1f%GF"}
	args = append(args, shas...)
	raw, err := git.NewCommand(args...).
		AddEnvs(
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=gpg.ssh.allowedSignersFile",
			"GIT_CONFIG_VALUE_0="+allowedSignersPath,
		).
		RunInDirWithTimeout(0, r.Path)
	if err != nil {
		return nil, err
	}

	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.Split(line, "\x1f")
		if len(parts) < 2 {
			continue
		}
		info := SignatureInfo{
			Present:  parts[1] != "N" && parts[1] != "",
			Verified: parts[1] == "G",
		}
		if len(parts) > 2 {
			info.Fingerprint = strings.TrimSpace(parts[2])
		}
		out[parts[0]] = info
	}
	return out, nil
}

var sshFingerprintRe = regexp.MustCompile(`SHA256:[A-Za-z0-9+/=]+`)

// TagSignature reports the signature state of a tag. Lightweight tags and
// unsigned annotated tags come back zero-valued.
func (r *Repository) TagSignature(allowedSignersPath, tag string) (SignatureInfo, error) {
	raw, err := git.NewCommand("cat-file", "tag", tag).RunInDirWithTimeout(0, r.Path)
	if err != nil {
		return SignatureInfo{}, nil // lightweight tag (or missing) — no signature to report
	}
	body := string(raw)
	if !strings.Contains(body, "-----BEGIN SSH SIGNATURE-----") &&
		!strings.Contains(body, "-----BEGIN PGP SIGNATURE-----") {
		return SignatureInfo{}, nil
	}
	info := SignatureInfo{Present: true}

	// verify-tag writes its verdict to stderr; exit 0 means the signature
	// checked out against the allowed signers.
	var stdout, stderr bytes.Buffer
	err = git.NewCommand("verify-tag", tag).
		AddEnvs(
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=gpg.ssh.allowedSignersFile",
			"GIT_CONFIG_VALUE_0="+allowedSignersPath,
		).
		RunInDirPipeline(&stdout, &stderr, r.Path)
	info.Verified = err == nil
	if fp := sshFingerprintRe.FindString(stderr.String()); fp != "" {
		info.Fingerprint = fp
	}
	return info, nil
}
