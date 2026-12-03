package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestRetireMobileAPKRemovesOnlyAPKSettings(t *testing.T) {
	env := parseEnv([]byte("# Uygulamada gösterilen mobil sürüm numarası.\nMOBILE_APP_VERSION=1.0.0\n# APK harici bir adresteyse (ör. GitHub release) o adres.\nMOBILE_APK_URL=https://example.com/old.apk\nexport MOBILE_APK_PATH=/app/mobile/spartask.apk\n# Google Play mağaza adresi.\nMOBILE_ANDROID_STORE_URL=https://play.google.com/store/apps/details?id=ai.spartask.mobile\nSPARTASK_PUBLIC_API_URL=https://api.example.com/api\n"))
	removed := retireMobileAPK(env)
	if len(removed) != 3 {
		t.Fatalf("removed keys: %v", removed)
	}
	for _, key := range env.keys() {
		if retiredMobileAPKKeys[key] {
			t.Fatal("retired assignment remains", key)
		}
	}
	if env.Get("MOBILE_ANDROID_STORE_URL") == "" || env.Get("SPARTASK_PUBLIC_API_URL") == "" {
		t.Fatal("unrelated settings changed")
	}
	text := string(env.Bytes())
	if strings.Contains(text, "old.apk") || strings.Contains(text, "mobil sürüm numarası") {
		t.Fatal("retired value or its comment retained:\n" + text)
	}
	before := env.Bytes()
	if again := retireMobileAPK(env); len(again) != 0 || !bytes.Equal(before, env.Bytes()) {
		t.Fatal("cleanup is not idempotent")
	}
}

func TestInstalledConfigRemovesMobileAPKSettings(t *testing.T) {
	s := installedStack(t, olderEnv+"\nMOBILE_APP_VERSION=1.0.0\nMOBILE_APK_URL=https://example.com/old.apk\n")
	before, err := os.ReadFile(s.path(".env"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := checkInstalledConfig(s)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.env.has("MOBILE_APP_VERSION") || cfg.env.has("MOBILE_APK_URL") {
		t.Fatal("draft retained retired mobile setting")
	}
	after, err := os.ReadFile(s.path(".env"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("read-only check wrote settings")
	}
	if _, err := prepareConfig(s); err != nil {
		t.Fatal(err)
	}
	saved, err := readEnvFile(s.path(".env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range saved.keys() {
		if retiredMobileAPKKeys[key] {
			t.Fatal("saved retired setting", key)
		}
	}
}
