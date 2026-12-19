package bivrotha

import (
	"crypto/sha1" //nolint:gosec // RFC 4122 name-based UUIDs are defined over SHA-1, not used for security
	"errors"
	"fmt"
	"strings"
)

// dnsNamespace is the RFC 4122 DNS namespace id 6ba7b810-9dad-11d1-80b4-00c04fd430c8.
var dnsNamespace = [16]byte{0x6b, 0xa7, 0xb8, 0x10, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}

// uuid5 is the RFC 4122 version 5 UUID of name under namespace.
func uuid5(namespace [16]byte, name string) [16]byte {
	h := sha1.New() //nolint:gosec
	h.Write(namespace[:])
	h.Write([]byte(name))
	var id [16]byte
	copy(id[:], h.Sum(nil))
	id[6] = id[6]&0x0f | 0x50
	id[8] = id[8]&0x3f | 0x80
	return id
}

// EventIDFrom is a deterministic event id (EV-18): a UUIDv5 whose namespace is UUIDv5(DNS namespace,
// namespace) and whose name is parts joined with U+001F, as UTF-8. Use the ids of the fact itself as
// the parts (EventIDFrom("orders", "shop-1", "o-1")), so every system that reports the fact derives
// the same id, in every SDK: the first send is accepted, the others come back duplicate. The
// namespace must not be empty.
func EventIDFrom(namespace string, parts ...string) (string, error) {
	if namespace == "" {
		return "", errors.New("bivrotha: EventIDFrom: namespace must be a non-empty string")
	}
	b := uuid5(uuid5(dnsNamespace, namespace), strings.Join(parts, "\x1f"))
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
