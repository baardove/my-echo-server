package indexer

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildID3v24Frame(id string, payload []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString(id)
	sz := len(payload)
	// ID3v2.4 syncsafe 28-bit frame size
	buf.WriteByte(byte((sz >> 21) & 0x7F))
	buf.WriteByte(byte((sz >> 14) & 0x7F))
	buf.WriteByte(byte((sz >> 7) & 0x7F))
	buf.WriteByte(byte(sz & 0x7F))
	buf.Write([]byte{0, 0}) // flags
	buf.Write(payload)
	return buf.Bytes()
}

func buildID3v24MP3(frames ...[]byte) []byte {
	var body bytes.Buffer
	for _, f := range frames {
		body.Write(f)
	}
	sz := body.Len()
	var out bytes.Buffer
	out.WriteString("ID3")
	out.WriteByte(4) // v2.4
	out.WriteByte(0) // rev 0
	out.WriteByte(0) // flags
	out.WriteByte(byte((sz >> 21) & 0x7F))
	out.WriteByte(byte((sz >> 14) & 0x7F))
	out.WriteByte(byte((sz >> 7) & 0x7F))
	out.WriteByte(byte(sz & 0x7F))
	out.Write(body.Bytes())
	// Append a valid MPEG1 Layer3 128kbps 44.1kHz frame header so parseMPEGFrame succeeds
	out.Write([]byte{0xFF, 0xFB, 0x90, 0x00})
	out.Write(make([]byte, 413))
	return out.Bytes()
}

func TestID3v24NulSeparatedGenresAndTextSanitization(t *testing.T) {
	// ID3v2.4 UTF-8 (enc=3) frames with NUL-separated multi-values
	tconPayload := append([]byte{3}, []byte("Pop\x00Synth-Pop\x00Electronic\x00New Wave\x00")...)
	tit2Payload := append([]byte{3}, []byte("Take On Me\x00Remix\x00")...)
	tpe1Payload := append([]byte{0}, []byte("a-ha\x00Morten Harket\x00")...)

	// UTF-16 with BOM (enc=1) multi-value ALBUM frame: "Hunting High" + NUL + "Deluxe"
	var talbBuf bytes.Buffer
	talbBuf.WriteByte(1)
	talbBuf.Write([]byte{0xFF, 0xFE}) // LE BOM
	for _, r := range "Hunting High" {
		_ = binary.Write(&talbBuf, binary.LittleEndian, uint16(r))
	}
	_ = binary.Write(&talbBuf, binary.LittleEndian, uint16(0))
	talbBuf.Write([]byte{0xFF, 0xFE}) // LE BOM for 2nd string
	for _, r := range "Deluxe" {
		_ = binary.Write(&talbBuf, binary.LittleEndian, uint16(r))
	}

	mp3Bytes := buildID3v24MP3(
		buildID3v24Frame("TIT2", tit2Payload),
		buildID3v24Frame("TPE1", tpe1Payload),
		buildID3v24Frame("TALB", talbBuf.Bytes()),
		buildID3v24Frame("TCON", tconPayload),
	)

	tmpFile := filepath.Join(t.TempDir(), "01 - Take On Me.mp3")
	if err := os.WriteFile(tmpFile, mp3Bytes, 0o644); err != nil {
		t.Fatal(err)
	}

	meta := ParseAudioFile(context.Background(), tmpFile, "mp3")

	for name, val := range map[string]string{
		"Title":       meta.Title,
		"Artist":      meta.Artist,
		"AlbumArtist": meta.AlbumArtist,
		"Album":       meta.Album,
	} {
		if strings.ContainsRune(val, '\x00') {
			t.Fatalf("%s contains NUL byte: %q", name, val)
		}
	}
	if meta.Title != "Take On Me; Remix" {
		t.Fatalf("unexpected Title: %q", meta.Title)
	}
	if meta.Artist != "a-ha; Morten Harket" {
		t.Fatalf("unexpected Artist: %q", meta.Artist)
	}
	if meta.Album != "Hunting High; Deluxe" {
		t.Fatalf("unexpected Album: %q", meta.Album)
	}
	if meta.Genre == nil || *meta.Genre != "Pop" {
		t.Fatalf("expected primary Genre 'Pop', got %v", meta.Genre)
	}
	if strings.ContainsRune(*meta.Genre, '\x00') {
		t.Fatalf("Genre contains NUL byte: %q", *meta.Genre)
	}
	wantTags := []string{"Pop", "Synth-Pop", "Electronic", "New Wave"}
	if len(meta.Tags) != len(wantTags) {
		t.Fatalf("expected tags %v, got %v", wantTags, meta.Tags)
	}
	for i, want := range wantTags {
		if meta.Tags[i] != want || strings.ContainsRune(meta.Tags[i], '\x00') {
			t.Fatalf("tag[%d] = %q, want %q", i, meta.Tags[i], want)
		}
	}
}

func TestNormalizeLongSemicolonGenreString(t *testing.T) {
	longGenre := "Europop;Pop;Eurodance;Bubblegum Dance;Dance-Pop;Hi-NRG;Synth-Pop;pop;Italo Disco;90s Dance;Club Classics"
	primary, tags := NormalizeGenreAndTags([]string{longGenre}, []string{"pop", "Club"})
	if primary != "Europop" {
		t.Fatalf("expected primary genre 'Europop', got %q", primary)
	}
	if len([]rune(primary)) > 50 {
		t.Fatalf("primary genre exceeds 50 runes: %q", primary)
	}
	if len(tags) != 11 {
		t.Fatalf("expected 11 deduplicated tags, got %d: %v", len(tags), tags)
	}
	// Ensure case-insensitive deduplication ("pop" not duplicated)
	seen := make(map[string]bool)
	for _, tg := range tags {
		if strings.ContainsRune(tg, '\x00') {
			t.Fatalf("tag contains NUL: %q", tg)
		}
		k := strings.ToLower(tg)
		if seen[k] {
			t.Fatalf("duplicate tag %q in %v", tg, tags)
		}
		seen[k] = true
	}

	// ID3v2.3 parenthesized genre references
	p2, t2 := NormalizeGenreAndTags([]string{"(17)Rock(13)Pop"}, nil)
	if p2 != "Rock" || len(t2) != 2 || t2[0] != "Rock" || t2[1] != "Pop" {
		t.Fatalf("unexpected parenthesized genre result: primary=%q tags=%v", p2, t2)
	}
}
