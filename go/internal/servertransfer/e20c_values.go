package servertransfer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/numeric"
)

var (
	e20cTimeType            = reflect.TypeOf(time.Time{})
	e20cDateType            = reflect.TypeOf(date.Date{})
	e20cDecimalType         = reflect.TypeOf(numeric.Decimal{})
	e20cEncryptedStringType = reflect.TypeOf(crypt.Encrypted[string]{})
	e20cAnyType             = reflect.TypeOf((*any)(nil)).Elem()
)

// e20cTimeLayouts are the forms a timestamp of a bundle or of a Postgres JSON
// row holds: the PHP SQL form, the JSON form of a Carbon instance, and ISO
// 8601.
var e20cTimeLayouts = []string{
	"2006-01-02T15:04:05.999999Z07:00",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

// e20cColumns maps a model's column names to their struct fields.
func e20cColumns(prototype any) map[string]reflect.StructField {
	modelType := reflect.TypeOf(prototype)
	for modelType.Kind() == reflect.Pointer {
		modelType = modelType.Elem()
	}
	columns := map[string]reflect.StructField{}
	for _, field := range db.Fields(modelType) {
		columns[field.Column] = modelType.FieldByIndex(field.Index)
	}

	return columns
}

// e20cPopulate copies the values of a row into a model struct, so the exported
// hooks of the model can normalize them.
func e20cPopulate(prototype any, values db.Values) {
	modelValue := reflect.ValueOf(prototype).Elem()
	for column, value := range values {
		field, known := e20cColumns(prototype)[column]
		if !known {
			continue
		}
		target := modelValue.FieldByIndex(field.Index)
		source := reflect.ValueOf(value)
		if !source.IsValid() || !source.Type().AssignableTo(target.Type()) {
			continue
		}
		target.Set(source)
	}
}

// e20cRow converts the columns of a payload into the values that an insert
// binds. A column that the model does not have is dropped, as the PHP importer
// drops it with onlyExistingColumns().
func e20cRow(prototype any, attributes map[string]any) (db.Values, error) {
	columns := e20cColumns(prototype)
	values := db.Values{}
	for column, raw := range attributes {
		field, known := columns[column]
		if !known {
			continue
		}
		converted, err := e20cConvert(raw, field.Type)
		if err != nil {
			return nil, fmt.Errorf("column %s: %w", column, err)
		}
		values[column] = converted
	}

	return values, nil
}

// e20cAdd sets one column of a row that a payload does not label as a column,
// such as a foreign key the importer resolves.
func e20cAdd(prototype any, values db.Values, column string, raw any) error {
	field, known := e20cColumns(prototype)[column]
	if !known {
		return fmt.Errorf("the model has no column %s", column)
	}
	converted, err := e20cConvert(raw, field.Type)
	if err != nil {
		return fmt.Errorf("column %s: %w", column, err)
	}
	values[column] = converted

	return nil
}

// e20cConvert turns a decoded JSON value into the Go type of a column.
func e20cConvert(raw any, target reflect.Type) (any, error) {
	if raw == nil {
		return nil, nil
	}
	if target == e20cAnyType {
		return raw, nil
	}
	if target.Kind() == reflect.Pointer {
		converted, err := e20cConvert(raw, target.Elem())
		if err != nil {
			return nil, err
		}
		pointer := reflect.New(target.Elem())
		pointer.Elem().Set(reflect.ValueOf(converted))

		return pointer.Interface(), nil
	}

	switch {
	case target == e20cTimeType:
		return e20cTime(raw)
	case target == e20cDateType:
		return e20cDate(raw)
	case target == e20cDecimalType:
		text, err := e20cNumberText(raw)
		if err != nil {
			return nil, err
		}

		return numeric.Parse(text)
	case target == e20cEncryptedStringType:
		text, ok := e20cPlainString(raw)
		if !ok {
			return nil, fmt.Errorf("expected a string, got %T", raw)
		}

		return crypt.Encrypted[string]{Value: text}, nil
	}

	name := target.Name()
	if strings.HasPrefix(name, "JSON[") {
		return e20cJSON(raw, target)
	}
	if strings.HasPrefix(name, "Encrypted[") {
		return e20cEncrypted(raw, target)
	}

	switch target.Kind() {
	case reflect.String:
		text, ok := e20cPlainString(raw)
		if !ok {
			return nil, fmt.Errorf("expected a string, got %T", raw)
		}

		return reflect.ValueOf(text).Convert(target).Interface(), nil
	case reflect.Bool:
		return e20cBool(raw), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		number, err := e20cInt64(raw)
		if err != nil {
			return nil, err
		}

		return reflect.ValueOf(number).Convert(target).Interface(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		number, err := e20cInt64(raw)
		if err != nil {
			return nil, err
		}

		return reflect.ValueOf(number).Convert(target).Interface(), nil
	case reflect.Float32, reflect.Float64:
		number, err := e20cFloat64(raw)
		if err != nil {
			return nil, err
		}

		return reflect.ValueOf(number).Convert(target).Interface(), nil
	case reflect.Slice:
		list, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("expected a list, got %T", raw)
		}
		out := reflect.MakeSlice(target, 0, len(list))
		for _, entry := range list {
			converted, err := e20cConvert(entry, target.Elem())
			if err != nil {
				return nil, err
			}
			out = reflect.Append(out, reflect.ValueOf(converted))
		}

		return out.Interface(), nil
	case reflect.Map:
		return e20cDecodeJSON(raw, target)
	}

	return nil, fmt.Errorf("unsupported column type %s", target)
}

// e20cJSON decodes a payload value into a db.JSON column.
func e20cJSON(raw any, target reflect.Type) (any, error) {
	value := reflect.New(target).Elem()
	field := value.FieldByName("V")
	decoded, err := e20cDecodeJSON(raw, field.Type())
	if err != nil {
		return nil, err
	}
	field.Set(reflect.ValueOf(decoded))

	return value.Interface(), nil
}

// e20cEncrypted wraps a payload value in a crypt.Encrypted column.
func e20cEncrypted(raw any, target reflect.Type) (any, error) {
	value := reflect.New(target).Elem()
	field := value.FieldByName("Value")
	converted, err := e20cConvert(raw, field.Type())
	if err != nil {
		return nil, err
	}
	field.Set(reflect.ValueOf(converted))

	return value.Interface(), nil
}

// e20cDecodeJSON carries a payload value through JSON into the target type.
func e20cDecodeJSON(raw any, target reflect.Type) (any, error) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	decoded := reflect.New(target)
	if err := json.Unmarshal(encoded, decoded.Interface()); err != nil {
		return nil, err
	}

	return decoded.Elem().Interface(), nil
}

// e20cTime parses a timestamp of a bundle or of a Postgres JSON row.
func e20cTime(raw any) (time.Time, error) {
	if value, ok := raw.(time.Time); ok {
		return value.UTC(), nil
	}
	text, ok := e20cPlainString(raw)
	if !ok {
		return time.Time{}, fmt.Errorf("expected a timestamp, got %T", raw)
	}
	for _, layout := range e20cTimeLayouts {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("cannot parse the timestamp %q", text)
}

// e20cDate parses a date column.
func e20cDate(raw any) (date.Date, error) {
	text, ok := e20cPlainString(raw)
	if !ok {
		return date.Date{}, fmt.Errorf("expected a date, got %T", raw)
	}

	return date.Parse(text)
}

// e20cPlainString renders a JSON scalar as its database text.
func e20cPlainString(raw any) (string, bool) {
	switch value := raw.(type) {
	case string:
		return value, true
	case json.Number:
		return value.String(), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case int:
		return strconv.Itoa(value), true
	case int64:
		return strconv.FormatInt(value, 10), true
	case int32:
		return strconv.FormatInt(int64(value), 10), true
	case int16:
		return strconv.FormatInt(int64(value), 10), true
	case bool:
		if value {
			return "1", true
		}

		return "0", true
	}

	return "", false
}

// e20cBool reads a JSON value as a boolean, the way PHP casts one.
func e20cBool(raw any) bool {
	switch value := raw.(type) {
	case bool:
		return value
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "true", "t", "yes", "on":
			return true
		}

		return false
	case float64:
		return value != 0
	case int64:
		return value != 0
	case int:
		return value != 0
	}

	return false
}

func e20cInt64(raw any) (int64, error) {
	switch value := raw.(type) {
	case float64:
		return int64(value), nil
	case int64:
		return value, nil
	case int32:
		return int64(value), nil
	case int16:
		return int64(value), nil
	case int:
		return int64(value), nil
	case json.Number:
		return value.Int64()
	case string:
		return strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	case bool:
		if value {
			return 1, nil
		}

		return 0, nil
	}

	return 0, fmt.Errorf("expected a number, got %T", raw)
}

func e20cFloat64(raw any) (float64, error) {
	switch value := raw.(type) {
	case float64:
		return value, nil
	case int64:
		return float64(value), nil
	case int32:
		return float64(value), nil
	case int:
		return float64(value), nil
	case json.Number:
		return value.Float64()
	case string:
		return strconv.ParseFloat(strings.TrimSpace(value), 64)
	}

	return 0, fmt.Errorf("expected a number, got %T", raw)
}

func e20cNumberText(raw any) (string, error) {
	switch value := raw.(type) {
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), nil
	case int64:
		return strconv.FormatInt(value, 10), nil
	case int32:
		return strconv.FormatInt(int64(value), 10), nil
	case int:
		return strconv.Itoa(value), nil
	case json.Number:
		return value.String(), nil
	case string:
		return strings.TrimSpace(value), nil
	}

	return "", fmt.Errorf("expected a number, got %T", raw)
}
