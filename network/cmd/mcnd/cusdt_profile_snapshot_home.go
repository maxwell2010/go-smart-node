package main

import (
	"errors"
	"os"
	"path/filepath"
)

const profileImportMarker = ".cusdt-profile-import-incomplete"

func validateCUSDTProfileImportHome(home string) error {
	if _, e := os.Lstat(filepath.Join(home, profileImportMarker)); e == nil {
		return errors.New("incomplete profile import home is quarantined")
	} else if !os.IsNotExist(e) {
		return e
	}
	return nil
}
