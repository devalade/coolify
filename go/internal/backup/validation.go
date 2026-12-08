package backup

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// AllowedExtensions are the file extensions of a backup that can be uploaded
// for a restore.
var AllowedExtensions = []string{
	"sql",
	"sql.gz",
	"gz",
	"zip",
	"tar",
	"tar.gz",
	"tgz",
	"dump",
	"bak",
	"bson",
	"bson.gz",
	"archive",
	"archive.gz",
	"bz2",
	"xz",
	"dmp",
	"db",
	"db.gz",
	"sqlite",
	"sqlite.gz",
	"sqlite3",
	"sqlite3.gz",
}

// p15DangerousExtensions are extensions that make a backup file executable by
// a web server or a shell, so a file that carries one is rejected even when
// its suffix is allowed.
var p15DangerousExtensions = map[string]bool{
	"asp":   true,
	"aspx":  true,
	"bat":   true,
	"bash":  true,
	"cgi":   true,
	"cmd":   true,
	"com":   true,
	"exe":   true,
	"htm":   true,
	"html":  true,
	"jar":   true,
	"js":    true,
	"jsp":   true,
	"php":   true,
	"php3":  true,
	"php4":  true,
	"php5":  true,
	"phtml": true,
	"pl":    true,
	"ps1":   true,
	"py":    true,
	"rb":    true,
	"sh":    true,
}

const (
	p15MaxScanBytes  = 50 * 1024 * 1024
	p15SampleBytes   = 4096
	p15GzipChunkSize = 1024 * 1024
)

// p15ExtensionSuffixes holds ".sql", ".sql.gz", and so on, longest first, so
// an archive of a dump resolves to its full extension.
var p15ExtensionSuffixes = p15SortedExtensionSuffixes()

// p15CopyBlock matches the header line that pg_dump writes before table data.
var p15CopyBlock = regexp.MustCompile(`(?m)^COPY .* FROM stdin;$`)

// p15CopyTerminator matches the line that ends table data.
var p15CopyTerminator = regexp.MustCompile(`(?m)^\\\.$`)

// p15PostgresMetaCommand matches psql meta-commands that run a shell command
// anywhere on a line. A backslash that is itself escaped does not count.
var p15PostgresMetaCommand = regexp.MustCompile(`(?mi)(?:^|[^\\])(?:\\\\)*\\(?:!|(?:o|out|gx?|w|write)[^\S\n][^\\\n]*\||copy[^\S\n].*program|(?:setenv|e|edit|ef|ev|i|ir|include|include_relative)(?:\s|$)|(?:[^nbv\s\\]|[nbv][^\s\\])[^\s\\]*[^\S\n][^\\\n]*` + "`" + `)`)

// p15PostgresProgramExecution matches a TO/FROM PROGRAM token pair, a
// server-side large-object import or export, or ALTER SYSTEM. PostgreSQL
// treats whitespace, a block comment, and a line comment as one separator.
var p15PostgresProgramExecution = regexp.MustCompile(`(?is)(?:from|to)(?:\s|/\*.*\*/|--[^\r\n]*[\r\n])+program|lo_(?:import|export)(?:\s|/\*.*\*/|--[^\r\n]*[\r\n])*\(|alter(?:\s|/\*.*\*/|--[^\r\n]*[\r\n])+system(?:\s|/\*.*\*/|--[^\r\n]*[\r\n])+(?:set|reset)`)

// Upload is the part of an uploaded file that the validator reads: the name
// the client sent, its size, and the temporary file it was stored in.
type Upload struct {
	OriginalName string
	Size         int64
	Path         string
}

// HasAllowedExtension reports whether a backup name ends in an extension that
// a restore accepts.
func HasAllowedExtension(name string) bool {
	_, ok := ExtensionFor(name)

	return ok
}

// ExtensionFor returns the allowed extension of a backup name without its
// dot, or false when the name does not carry one.
func ExtensionFor(name string) (string, bool) {
	lower := strings.ToLower(name)
	for _, suffix := range p15ExtensionSuffixes {
		if !strings.HasSuffix(lower, suffix) {
			continue
		}

		stem := lower[:len(lower)-len(suffix)]
		if stem == "" || strings.HasSuffix(stem, ".") {
			return "", false
		}

		for _, part := range strings.Split(stem, ".") {
			if p15DangerousExtensions[part] {
				return "", false
			}
		}

		return suffix[1:], true
	}

	return "", false
}

// IsUploadAllowed reports whether a file may be uploaded for a restore: it is
// within the size limit, carries an allowed extension, and its first bytes
// match that extension.
func IsUploadAllowed(file Upload, maxBytes int64) bool {
	if file.Size < 0 || file.Size > maxBytes {
		return false
	}

	extension, ok := ExtensionFor(file.OriginalName)
	if !ok {
		return false
	}

	return p15ContentMatchesExtension(file.Path, extension)
}

// FileContainsPostgresProgramExecution reports whether a backup file, which may
// be gzipped, carries PostgreSQL restore directives that run an OS command.
func FileContainsPostgresProgramExecution(path string) bool {
	contents, ok := p15ReadPossiblyGzippedText(path)
	if !ok {
		return false
	}

	return ContainsPostgresProgramExecution(contents)
}

// ContainsPostgresProgramExecution reports whether SQL text carries PostgreSQL
// restore directives that run an OS command.
func ContainsPostgresProgramExecution(sql string) bool {
	if strings.HasPrefix(sql, "PGDMP") {
		return false
	}

	sql = p15WithoutCopyData(sql)

	if p15PostgresMetaCommand.MatchString(sql) {
		return true
	}

	return p15PostgresProgramExecution.MatchString(sql)
}

// p15WithoutCopyData removes the table data of COPY ... FROM stdin blocks:
// rows are data, not SQL, and ordinary text such as "how to program" matched
// the patterns.
func p15WithoutCopyData(sql string) string {
	var kept strings.Builder
	offset := 0

	for {
		block := p15CopyBlock.FindStringIndex(sql[offset:])
		if block == nil {
			break
		}

		dataStart := offset + block[1]
		kept.WriteString(sql[offset:dataStart])

		end := len(sql)
		if terminator := p15CopyTerminator.FindStringIndex(sql[dataStart:]); terminator != nil {
			end = dataStart + terminator[1]
		}
		offset = end
	}

	kept.WriteString(sql[offset:])

	return kept.String()
}

func p15SortedExtensionSuffixes() []string {
	suffixes := make([]string, 0, len(AllowedExtensions))
	for _, extension := range AllowedExtensions {
		suffixes = append(suffixes, "."+extension)
	}
	sort.Slice(suffixes, func(i, j int) bool {
		if len(suffixes[i]) != len(suffixes[j]) {
			return len(suffixes[i]) > len(suffixes[j])
		}

		return suffixes[i] > suffixes[j]
	})

	return suffixes
}

func p15ContentMatchesExtension(path, extension string) bool {
	sample := p15Sample(path)

	switch extension {
	case "sql":
		return p15LooksLikeText(sample)
	case "sql.gz", "gz", "tar.gz", "tgz", "bson.gz", "archive.gz", "db.gz", "sqlite.gz", "sqlite3.gz":
		return bytes.HasPrefix(sample, []byte("\x1f\x8b"))
	case "zip":
		return bytes.HasPrefix(sample, []byte("PK\x03\x04")) ||
			bytes.HasPrefix(sample, []byte("PK\x05\x06")) ||
			bytes.HasPrefix(sample, []byte("PK\x07\x08"))
	case "tar":
		return len(sample) >= 262 && string(sample[257:262]) == "ustar"
	case "bz2":
		return bytes.HasPrefix(sample, []byte("BZh"))
	case "xz":
		return bytes.HasPrefix(sample, []byte("\xfd7zXZ\x00"))
	case "dump", "bak", "archive", "dmp":
		return bytes.HasPrefix(sample, []byte("PGDMP")) || p15LooksLikeText(sample)
	case "bson":
		return p15LooksLikeBson(path, sample)
	case "db", "sqlite", "sqlite3":
		return bytes.HasPrefix(sample, []byte("SQLite format 3\x00"))
	default:
		return false
	}
}

func p15Sample(path string) []byte {
	handle, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer handle.Close()

	sample := make([]byte, p15SampleBytes)
	read, _ := io.ReadFull(handle, sample)

	return sample[:read]
}

func p15ReadPossiblyGzippedText(path string) (string, bool) {
	handle, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer handle.Close()

	magic := make([]byte, 2)
	read, _ := io.ReadFull(handle, magic)
	if read == 2 && string(magic) == "\x1f\x8b" {
		if _, err := handle.Seek(0, io.SeekStart); err != nil {
			return "", false
		}
		reader, err := gzip.NewReader(handle)
		if err != nil {
			return "", false
		}
		defer reader.Close()

		data := make([]byte, 0, p15GzipChunkSize)
		chunk := make([]byte, p15GzipChunkSize)
		for len(data) < p15MaxScanBytes {
			count, readErr := reader.Read(chunk)
			if count > 0 {
				data = append(data, chunk[:count]...)
			}
			if readErr != nil {
				break
			}
		}

		return string(data), true
	}

	if _, err := handle.Seek(0, io.SeekStart); err != nil {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(handle, p15MaxScanBytes))
	if err != nil {
		return "", false
	}

	return string(data), true
}

func p15LooksLikeText(sample []byte) bool {
	if len(sample) == 0 || bytes.IndexByte(sample, 0) >= 0 {
		return false
	}

	return utf8.Valid(sample)
}

func p15LooksLikeBson(path string, sample []byte) bool {
	if len(sample) < 5 {
		return false
	}

	documentLength := uint32(sample[0]) | uint32(sample[1])<<8 | uint32(sample[2])<<16 | uint32(sample[3])<<24

	var fileSize int64
	if info, err := os.Stat(path); err == nil {
		fileSize = info.Size()
	}

	return documentLength >= 5 && int64(documentLength) <= fileSize
}
