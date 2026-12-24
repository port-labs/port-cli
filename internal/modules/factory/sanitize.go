package factory

import (
	"reflect"
	"strings"
	"unicode"
)

// Text from the API mustn't send escape sequences to the terminal.
func cleanText(s string) string {
	if !HasUnsafeControl(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isUnsafeControl(r) {
			return -1
		}
		return r
	}, s)
}

func HasUnsafeControl(s string) bool { return strings.ContainsFunc(s, isUnsafeControl) }

func isUnsafeControl(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }

// Raw JSON is left alone; clean it when decoding it.
func cleanStrings(v any) { cleanValue(reflect.ValueOf(v)) }

func cleanValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			cleanValue(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				cleanValue(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := range v.Len() {
			cleanValue(v.Index(i))
		}
	case reflect.Map:
		// Map entries aren't addressable: clean copies and store them back.
		for _, key := range v.MapKeys() {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(key))
			cleanValue(elem)
			newKey := key
			if key.Kind() == reflect.String {
				newKey = reflect.ValueOf(cleanText(key.String())).Convert(key.Type())
				v.SetMapIndex(key, reflect.Value{})
			}
			v.SetMapIndex(newKey, elem)
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(cleanText(v.String()))
		}
	}
}
