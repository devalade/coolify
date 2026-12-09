package middleware

import (
	"fmt"
	"strconv"
	"strings"
)

// u007ParsePHPArray decodes the top-level array PHP writes into the cache:
// the maintenance payload is an array of strings, integers, booleans, and
// nested arrays, so the parser handles those values and rejects the rest.
func u007ParsePHPArray(text string) (map[string]any, error) {
	reader := &u007PHPReader{raw: strings.TrimSpace(text)}

	value, err := reader.value()
	if err != nil {
		return nil, err
	}

	array, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the payload is %T, not an array", value)
	}

	return array, nil
}

// u007PHPReader walks a serialize()d value.
type u007PHPReader struct {
	raw string
	at  int
}

func (p *u007PHPReader) value() (any, error) {
	switch {
	case strings.HasPrefix(p.rest(), "a:"):
		return p.array()
	case strings.HasPrefix(p.rest(), "s:"):
		return p.text()
	case strings.HasPrefix(p.rest(), "i:"):
		return p.integer()
	case strings.HasPrefix(p.rest(), "b:"):
		return p.boolean()
	case strings.HasPrefix(p.rest(), "d:"):
		return p.decimal()
	case strings.HasPrefix(p.rest(), "N;"):
		p.at += 2

		return nil, nil
	}

	return nil, fmt.Errorf("unsupported value at byte %d: %q", p.at, p.rest())
}

func (p *u007PHPReader) array() (map[string]any, error) {
	if err := p.expect("a:"); err != nil {
		return nil, err
	}

	count, err := p.numberUntil(':')
	if err != nil {
		return nil, err
	}
	if err := p.expect("{"); err != nil {
		return nil, err
	}

	array := make(map[string]any, count)
	for range count {
		key, err := p.key()
		if err != nil {
			return nil, err
		}

		value, err := p.value()
		if err != nil {
			return nil, err
		}
		array[key] = value
	}
	if err := p.expect("}"); err != nil {
		return nil, err
	}

	return array, nil
}

func (p *u007PHPReader) key() (string, error) {
	switch {
	case strings.HasPrefix(p.rest(), "s:"):
		return p.text()
	case strings.HasPrefix(p.rest(), "i:"):
		number, err := p.integer()
		if err != nil {
			return "", err
		}

		return strconv.FormatInt(number, 10), nil
	}

	return "", fmt.Errorf("unsupported array key at byte %d: %q", p.at, p.rest())
}

func (p *u007PHPReader) text() (string, error) {
	if err := p.expect("s:"); err != nil {
		return "", err
	}

	length, err := p.numberUntil(':')
	if err != nil {
		return "", err
	}
	if err := p.expect(`"`); err != nil {
		return "", err
	}

	start := p.at
	end := start + length
	if end > len(p.raw) {
		return "", fmt.Errorf("the string at byte %d runs past the payload", start)
	}
	p.at = end

	if err := p.expect(`";`); err != nil {
		return "", err
	}

	return p.raw[start:end], nil
}

func (p *u007PHPReader) integer() (int64, error) {
	if err := p.expect("i:"); err != nil {
		return 0, err
	}

	number, err := p.numberUntil(';')
	if err != nil {
		return 0, err
	}

	return int64(number), nil
}

func (p *u007PHPReader) boolean() (bool, error) {
	if err := p.expect("b:"); err != nil {
		return false, err
	}

	number, err := p.numberUntil(';')
	if err != nil {
		return false, err
	}

	return number != 0, nil
}

func (p *u007PHPReader) decimal() (float64, error) {
	if err := p.expect("d:"); err != nil {
		return 0, err
	}

	end := strings.IndexByte(p.rest(), ';')
	if end < 0 {
		return 0, fmt.Errorf("the decimal at byte %d has no end", p.at)
	}
	number, err := strconv.ParseFloat(p.rest()[:end], 64)
	if err != nil {
		return 0, fmt.Errorf("parse the decimal at byte %d: %w", p.at, err)
	}
	p.at += end + 1

	return number, nil
}

func (p *u007PHPReader) numberUntil(delimiter byte) (int, error) {
	end := strings.IndexByte(p.rest(), delimiter)
	if end < 0 {
		return 0, fmt.Errorf("the length at byte %d has no %q", p.at, delimiter)
	}
	number, err := strconv.Atoi(p.rest()[:end])
	if err != nil {
		return 0, fmt.Errorf("parse the number at byte %d: %w", p.at, err)
	}
	p.at += end + 1

	return number, nil
}

func (p *u007PHPReader) expect(token string) error {
	if !strings.HasPrefix(p.rest(), token) {
		return fmt.Errorf("expected %q at byte %d, found %q", token, p.at, p.rest())
	}
	p.at += len(token)

	return nil
}

func (p *u007PHPReader) rest() string {
	return p.raw[p.at:]
}
