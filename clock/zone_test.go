package clock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func load(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// TestZone: the link says the zone; TZ goes before it; and where nothing
// says a name, the time is right all the same.
func TestZone(t *testing.T) {
	dir := t.TempDir()
	link := func(name, to string) string {
		at := filepath.Join(dir, name)
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	copied := filepath.Join(dir, "copied")
	if err := os.WriteFile(copied, []byte("TZif"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := time.FixedZone("Local", 9*3600) // as time.Local is with no TZ
	at := time.Date(2031, 5, 6, 15, 30, 0, 0, time.UTC)
	for _, tt := range []struct {
		name      string
		local     *time.Location
		link      string
		day, zone string
	}{
		{"macOS", local, link("mac", "/var/db/timezone/zoneinfo/America/New_York"), "2031-05-06", "America/New_York"},
		{"Linux", local, link("linux", "../usr/share/zoneinfo/Asia/Tokyo"), "2031-05-07", "Asia/Tokyo"},
		{"TZ", load(t, "Europe/Paris"), link("other", "/usr/share/zoneinfo/Asia/Tokyo"), "2031-05-06", "Europe/Paris"},
		{"TZ, a path", time.FixedZone("/usr/share/zoneinfo/Asia/Tokyo", 9*3600), copied, "2031-05-07", "Asia/Tokyo"},
		{"a copy, no link", local, copied, "2031-05-07", "UTC+09:00"},
		{"nothing there", local, filepath.Join(dir, "none"), "2031-05-07", "UTC+09:00"},
		{"a link to nowhere known", local, link("odd", "/usr/share/zoneinfo/Moon/Base"), "2031-05-07", "UTC+09:00"},
	} {
		day, zone := Day(at, zone(tt.local, tt.link))
		if day != tt.day || zone != tt.zone {
			t.Errorf("%s: %s %s, want %s %s", tt.name, day, zone, tt.day, tt.zone)
		}
	}
}

// TestZoneNow: the zone of this computer has a name, whatever it is, and its
// time is the computer's.
func TestZoneNow(t *testing.T) {
	now := time.Now()
	if _, zone := Day(now, Zone()); zone == "" || zone == "Local" {
		t.Errorf("the zone of this computer is called %q", zone)
	}
	_, want := now.Zone()
	if _, got := now.In(Zone()).Zone(); got != want {
		t.Errorf("it is %ds from UTC in it, and %ds here", got, want)
	}
}

// TestDaySummer: a zone without a name is told by how far it is from UTC on
// that day.
func TestDaySummer(t *testing.T) {
	paris := load(t, "Europe/Paris")
	for _, tt := range []struct {
		at  time.Time
		day string
	}{
		{time.Date(2031, 1, 6, 23, 30, 0, 0, time.UTC), "2031-01-07"},
		{time.Date(2031, 7, 6, 21, 59, 0, 0, time.UTC), "2031-07-06"}, // two hours in summer
		{time.Date(2031, 7, 6, 22, 0, 0, 0, time.UTC), "2031-07-07"},
	} {
		if day, _ := Day(tt.at, paris); day != tt.day {
			t.Errorf("%s: %s, want %s", tt.at, day, tt.day)
		}
	}
	if _, zone := Day(time.Now(), time.FixedZone("", -(3*3600+1800))); zone != "UTC-03:30" {
		t.Errorf("a zone with no name is called %s", zone)
	}
}
