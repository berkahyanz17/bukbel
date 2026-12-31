package config

import "testing"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.GmailLabel != "bukbel" {
		t.Errorf("label = %q", c.GmailLabel)
	}
	if c.Location.String() != "Asia/Jakarta" {
		t.Errorf("tz = %q", c.Location)
	}
	if c.DryRun {
		t.Error("DryRun should default to false")
	}
}

func TestLoadOverrides(t *testing.T) {
	c, err := Load(env(map[string]string{"GMAIL_LABEL": "x", "TZ": "UTC", "DRY_RUN": "1"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.GmailLabel != "x" || c.Location.String() != "UTC" || !c.DryRun {
		t.Errorf("got %+v", c)
	}
}

func TestLoadBadTZ(t *testing.T) {
	if _, err := Load(env(map[string]string{"TZ": "Nowhere/Land"})); err == nil {
		t.Fatal("expected error")
	}
}

func TestValidate(t *testing.T) {
	c, _ := Load(env(nil))
	err := c.ValidateSync()
	if err == nil {
		t.Fatal("expected missing env error")
	}
	want := "missing required env: GOOGLE_OAUTH_CLIENT_ID, GOOGLE_OAUTH_CLIENT_SECRET, GOOGLE_OAUTH_REFRESH_TOKEN, GOOGLE_SA_KEY_JSON or GOOGLE_SA_KEY_FILE, SHEET_ID"
	if err.Error() != want {
		t.Errorf("got %q", err)
	}
	if c.ValidateSite() == nil {
		t.Error("site validation should fail without env")
	}
	full, _ := Load(env(map[string]string{
		"GOOGLE_OAUTH_CLIENT_ID": "a", "GOOGLE_OAUTH_CLIENT_SECRET": "b", "GOOGLE_OAUTH_REFRESH_TOKEN": "c",
		"GOOGLE_SA_KEY_JSON": "{}", "SHEET_ID": "s", "SITE_PASSPHRASE": "p",
	}))
	if err := full.ValidateSync(); err != nil {
		t.Error(err)
	}
	if err := full.ValidateSite(); err != nil {
		t.Error(err)
	}
}

func TestLookbackDays(t *testing.T) {
	c, _ := Load(env(nil))
	if c.LookbackDays != 30 {
		t.Errorf("default = %d", c.LookbackDays)
	}
	c, err := Load(env(map[string]string{"LOOKBACK_DAYS": "0"}))
	if err != nil || c.LookbackDays != 0 {
		t.Errorf("0: %+v %v", c, err)
	}
	for _, bad := range []string{"abc", "-1", "99999"} {
		if _, err := Load(env(map[string]string{"LOOKBACK_DAYS": bad})); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
