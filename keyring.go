package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// agy CLI stores its Google OAuth token in Windows Credential Manager under this
// target name (see keyring.go inside the agy binary). Saving that blob per
// account lets us switch sessions without the browser OAuth flow.
// Google Antigravity renamed the target in the "unified" OAuth storage change
// (agy >= 1.5.30): "gemini:antigravity" -> "gemini:antigravity-unified".
const agyCredTarget = "gemini:antigravity-unified"
const agyCredUser = "antigravity-unified"

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	credErrNotFound         = 1168
	cryptProtectUIForbid    = 0x1
)

type filetime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

type credentialW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	advapi32       = syscall.NewLazyDLL("advapi32.dll")
	crypt32        = syscall.NewLazyDLL("crypt32.dll")
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	procCredReadW  = advapi32.NewProc("CredReadW")
	procCredWriteW = advapi32.NewProc("CredWriteW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
	procProtect    = crypt32.NewProc("CryptProtectData")
	procUnprotect  = crypt32.NewProc("CryptUnprotectData")
	procLocalFree  = kernel32.NewProc("LocalFree")
)

// readAgyCredential returns the raw credential blob currently stored for agy.
func readAgyCredential() ([]byte, error) {
	target, err := syscall.UTF16PtrFromString(agyCredTarget)
	if err != nil {
		return nil, err
	}
	var cred *credentialW
	ok, _, callErr := procCredReadW.Call(
		uintptr(unsafe.Pointer(target)),
		uintptr(credTypeGeneric),
		0,
		uintptr(unsafe.Pointer(&cred)),
	)
	if ok == 0 {
		if callErr == syscall.Errno(credErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("CredRead: %w", callErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	if cred == nil || cred.CredentialBlob == nil || cred.CredentialBlobSize == 0 {
		return nil, nil
	}
	blob := make([]byte, cred.CredentialBlobSize)
	copy(blob, unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize))
	return blob, nil
}

// writeAgyCredential replaces agy's stored credential with blob.
func writeAgyCredential(blob []byte) error {
	if len(blob) == 0 {
		return errors.New("credential rỗng")
	}
	target, err := syscall.UTF16PtrFromString(agyCredTarget)
	if err != nil {
		return err
	}
	user, err := syscall.UTF16PtrFromString(agyCredUser)
	if err != nil {
		return err
	}
	cred := credentialW{
		Type:               credTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     &blob[0],
		Persist:            credPersistLocalMachine,
		UserName:           user,
	}
	ok, _, callErr := procCredWriteW.Call(uintptr(unsafe.Pointer(&cred)), 0)
	if ok == 0 {
		return fmt.Errorf("CredWrite: %w", callErr)
	}
	return nil
}

func deleteAgyCredential() error {
	target, err := syscall.UTF16PtrFromString(agyCredTarget)
	if err != nil {
		return err
	}
	ok, _, callErr := procCredDelete.Call(
		uintptr(unsafe.Pointer(target)),
		uintptr(credTypeGeneric),
		0,
	)
	if ok == 0 && callErr != syscall.Errno(credErrNotFound) {
		return fmt.Errorf("CredDelete: %w", callErr)
	}
	return nil
}

// protectSecret seals a secret with DPAPI (current Windows user) so the refresh
// token is not readable in plain text inside state.json.
func protectSecret(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("dữ liệu rỗng")
	}
	in := dataBlob{cbData: uint32(len(data)), pbData: &data[0]}
	var out dataBlob
	ok, _, callErr := procProtect.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		uintptr(cryptProtectUIForbid),
		uintptr(unsafe.Pointer(&out)),
	)
	if ok == 0 {
		return nil, fmt.Errorf("CryptProtectData: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	sealed := make([]byte, out.cbData)
	copy(sealed, unsafe.Slice(out.pbData, out.cbData))
	return sealed, nil
}

func unprotectSecret(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, errors.New("dữ liệu rỗng")
	}
	in := dataBlob{cbData: uint32(len(sealed)), pbData: &sealed[0]}
	var out dataBlob
	ok, _, callErr := procUnprotect.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		uintptr(cryptProtectUIForbid),
		uintptr(unsafe.Pointer(&out)),
	)
	if ok == 0 {
		return nil, fmt.Errorf("CryptUnprotectData: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	plain := make([]byte, out.cbData)
	copy(plain, unsafe.Slice(out.pbData, out.cbData))
	return plain, nil
}

func encodeSecret(sealed []byte) string {
	return base64.StdEncoding.EncodeToString(sealed)
}

func decodeSecret(encoded string) []byte {
	if encoded == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	return raw
}

// credentialEmail extracts the account email embedded in an agy keyring blob.
func credentialEmail(blob []byte) string {
	var payload struct {
		Email string `json:"id_token_email"`
	}
	if err := json.Unmarshal(blob, &payload); err != nil {
		return ""
	}
	return payload.Email
}

// ensureUnifiedFlag normalizes a saved blob to the current "unified" credential
// shape. Blobs captured before the Antigravity OAuth storage change carry no
// "unified" marker; the newer CLI reader expects it, so add it when replaying a
// legacy blob. Returns the original bytes untouched when the marker is already
// present or the blob is not JSON.
func ensureUnifiedFlag(blob []byte) []byte {
	var m map[string]any
	if err := json.Unmarshal(blob, &m); err != nil {
		return blob
	}
	if _, ok := m["unified"]; ok {
		return blob
	}
	m["unified"] = true
	out, err := json.Marshal(m)
	if err != nil {
		return blob
	}
	return out
}
