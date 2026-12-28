package clock

import (
	"os"
	"strings"
	"time"
)

// Lesson 80: what day it is, for whom.
//
// "Today" is the day where the user is. When it is nine in the evening in
// New York, it is tomorrow in UTC, and a note of the user's dated by UTC is
// dated wrong for a part of every day, in most of the world.

// Zone is the time zone of the computer, as it is set now: a program that
// runs for a week, on a computer that travels, asks each time. time.Local
// does not do for that: Go reads the zone once, as the program starts. Nor
// does its name say which zone it is: it is "Local", unless the variable TZ
// says another.
func Zone() *time.Location { return zone(time.Local, "/etc/localtime") }

// zone is Zone, with link for the link that says the zone: on macOS and most
// Linuxes it leads to the zone's file, …/zoneinfo/Asia/Tokyo. Where it is no
// link, in many a container, local's time is right and only its name is not
// known.
func zone(local *time.Location, link string) *time.Location {
	if local.String() != "Local" { // TZ says it, or there is no file at all: UTC
		return local
	}
	to, err := os.Readlink(link)
	if err != nil {
		return local
	}
	if loc, err := time.LoadLocation(ZoneName(to)); err == nil {
		return loc
	}
	return local
}

// ZoneName is a zone's name as the database of time zones has it,
// "Asia/Tokyo", of the path of its file; any other name as it is.
func ZoneName(name string) string {
	if _, after, ok := strings.Cut(name, "/zoneinfo/"); ok {
		return after
	}
	return name
}

// Day is the day at t in the zone in, and the name of that zone; "UTC+09:00"
// if it has none to give.
func Day(t time.Time, in *time.Location) (day, zone string) {
	t = t.In(in)
	if zone = ZoneName(in.String()); zone == "" || zone == "Local" {
		zone = t.Format("UTC-07:00")
	}
	return t.Format(time.DateOnly), zone
}
