// Package ids makes the ids kcodex gives what it names: a session, an
// installation, a request. They are UUIDs (RFC 9562), the kind Codex
// uses, written the usual way: 36 characters, lower-case hex in five
// groups. Lesson 30.
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"time"
)

// NewV4 is a random UUID (version 4): 122 random bits. Codex names its
// installations so (installation_id.rs: Uuid::new_v4).
func NewV4() string {
	var u [16]byte
	_, _ = rand.Read(u[:]) // crypto/rand.Read never fails
	return format(u, 4)
}

// NewV7 is a UUID (version 7) that begins with the time, in milliseconds
// since 1970: ids made later sort after, and say when they were made.
// The other 74 bits are random. Codex names its sessions, threads and
// submissions so (Uuid::now_v7).
func NewV7() string { return newV7(time.Now()) }

func newV7(now time.Time) string {
	var u [16]byte
	_, _ = rand.Read(u[6:])
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(now.UnixMilli()))
	copy(u[:6], ms[2:]) // 48 bits of milliseconds
	return format(u, 7)
}

// format sets the version and the variant (10xx) of u, and writes it.
func format(u [16]byte, version byte) string {
	u[6] = u[6]&0x0f | version<<4
	u[8] = u[8]&0x3f | 0x80
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:], u[10:])
	return string(b[:])
}

// Valid reports whether s is a UUID written the usual way:
// 8-4-4-4-12 hex digits, either case.
func Valid(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", rune(c)) {
				return false
			}
		}
	}
	return true
}
