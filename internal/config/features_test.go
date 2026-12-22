package config

import (
	"testing"

	"github.com/SSujitX/redgres/internal/changes"
)

func TestLoadFeaturesRemembersWhatTheServerDecides(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_FEATURE_POSTGRES_ROW_EDIT", "on")
	t.Setenv("REDGRES_FEATURE_REDIS_KEY_DELETE", "off")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FeatureOn(changes.RowEdit) || cfg.FeatureOn(changes.RedisDelete) || cfg.FeatureOn(changes.RedisEdit) {
		t.Fatalf("features = %+v", cfg)
	}
	for name, want := range map[changes.Name]bool{changes.RowEdit: true, changes.RedisDelete: true, changes.RedisEdit: false, changes.Drop: false} {
		if cfg.FeaturesFixed[name] != want {
			t.Errorf("%s fixed = %v, want %v", name, cfg.FeaturesFixed[name], want)
		}
	}
}
