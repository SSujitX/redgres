package copies

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	machineID = "/etc/machine-id"
	// vaultKeyFile belongs to root. The settings name it too, but the console can write
	// those.
	vaultKeyFile = "/etc/redgres/secrets/legacy-vault-secret"
)

// InstalledCatalog is the folder of the backups of this server. The console can change the
// settings, but in another folder only files that belong to it would be taken.
func InstalledCatalog() (string, error) {
	const key = "REDGRES_BACKUP_CATALOG"
	values, err := config.InstalledValues(config.DefaultEnvFile, key)
	if err != nil {
		return "", err
	}
	path := values[key]
	if path == "" {
		return "", errors.New(key + " is not set, so this server makes no backups")
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New(key + " must be a plain absolute path")
	}
	return path, nil
}

// InstalledVaultKey is empty on an installation without one.
func InstalledVaultKey() ([]byte, error) {
	key, err := securefile.ReadRegular(vaultKeyFile, func(mode fs.FileMode) error {
		if mode.Perm()&0o077 != 0 {
			return errors.New("others can read the key of the vault")
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return key, err
}
