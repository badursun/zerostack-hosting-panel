package archive

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
)

// checkEntryCount reads the entry count from the archive's end record (ZIP64 included) without
// parsing the central directory, and refuses archives with more entries than the limit or a
// central directory far larger than that many entries can need. Anything it cannot read is left
// to the ZIP reader, which reports it as invalid.
func checkEntryCount(zipPath string, lim Limits) error {
	if lim.MaxEntries <= 0 {
		return nil
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	// The end record is 22 bytes plus a comment of at most 64 KB, at the very end.
	tail := int64(22 + 0xffff)
	if tail > st.Size() {
		tail = st.Size()
	}
	buf := make([]byte, tail)
	if _, err := f.ReadAt(buf, st.Size()-tail); err != nil && err != io.EOF {
		return nil
	}
	at := bytes.LastIndex(buf, []byte("PK\x05\x06"))
	if at < 0 || len(buf)-at < 22 {
		return nil
	}
	eocd := buf[at:]
	entries := uint64(binary.LittleEndian.Uint16(eocd[10:12]))
	dirSize := uint64(binary.LittleEndian.Uint32(eocd[12:16]))
	if entries == 0xffff || dirSize == 0xffffffff {
		// ZIP64: the locator sits just before the end record and points at the ZIP64 end record.
		if at < 20 || !bytes.Equal(buf[at-20:at-16], []byte("PK\x06\x07")) {
			return nil
		}
		off := int64(binary.LittleEndian.Uint64(buf[at-20+8 : at-20+16]))
		rec := make([]byte, 56)
		if off < 0 || off > st.Size()-56 {
			return fail("archive.invalid", "")
		}
		if _, err := f.ReadAt(rec, off); err != nil || !bytes.Equal(rec[:4], []byte("PK\x06\x06")) {
			return nil
		}
		entries = binary.LittleEndian.Uint64(rec[32:40])
		dirSize = binary.LittleEndian.Uint64(rec[40:48])
	}
	// A central directory entry is 46 bytes plus its name (at most 1024 bytes here) and extras.
	if entries > uint64(lim.MaxEntries) || dirSize > uint64(lim.MaxEntries)*(46+1024+256) {
		return fail("archive.too_many_files", "")
	}
	return nil
}
