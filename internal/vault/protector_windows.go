//go:build windows

package vault

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var dpapiEntropyV1 = []byte("routehelm-v1-vault-master")

var legacyDPAPIEntropies = [][]byte{
	[]byte("routehelm-vault-v1"),
	[]byte("routehelm-mvp-vault-v1"),
	nil,
}

func IsDPAPISupported() bool { return true }

func protectMasterKey(plain []byte, _ string) ([]byte, error) {
	return protectWithEntropy(plain, dpapiEntropyV1)
}

func unprotectMasterKey(blob []byte, _ string) ([]byte, error) {
	return unprotectWithEntropy(blob, dpapiEntropyV1)
}

// UnwrapLegacyDPAPI attempts to unwrap a legacy data/vault.key.dpapi blob using known legacy entropies.
func UnwrapLegacyDPAPI(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, errors.New("empty legacy dpapi blob")
	}
	var lastErr error
	for _, ent := range legacyDPAPIEntropies {
		plain, err := unprotectWithEntropy(blob, ent)
		if err == nil && len(plain) == 32 {
			return plain, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("failed to unwrap legacy dpapi key")
	}
	return nil, lastErr
}

func protectWithEntropy(plain, entropy []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("cannot protect empty data")
	}
	inBlob := windows.DataBlob{
		Size: uint32(len(plain)),
		Data: &plain[0],
	}
	var entPtr *windows.DataBlob
	if len(entropy) > 0 {
		entPtr = &windows.DataBlob{
			Size: uint32(len(entropy)),
			Data: &entropy[0],
		}
	}
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, entPtr, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("CryptProtectData: %w", err)
	}
	if outBlob.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	}
	out := make([]byte, outBlob.Size)
	if outBlob.Size > 0 && outBlob.Data != nil {
		copy(out, unsafe.Slice(outBlob.Data, outBlob.Size))
	}
	return out, nil
}

func unprotectWithEntropy(cipherBlob, entropy []byte) ([]byte, error) {
	if len(cipherBlob) == 0 {
		return nil, errors.New("cannot unprotect empty data")
	}
	inBlob := windows.DataBlob{
		Size: uint32(len(cipherBlob)),
		Data: &cipherBlob[0],
	}
	var entPtr *windows.DataBlob
	if len(entropy) > 0 {
		entPtr = &windows.DataBlob{
			Size: uint32(len(entropy)),
			Data: &entropy[0],
		}
	}
	var outBlob windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, entPtr, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("CryptUnprotectData: %w", err)
	}
	if outBlob.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	}
	out := make([]byte, outBlob.Size)
	if outBlob.Size > 0 && outBlob.Data != nil {
		copy(out, unsafe.Slice(outBlob.Data, outBlob.Size))
	}
	return out, nil
}
