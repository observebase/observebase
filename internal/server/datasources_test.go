package server

import (
	"reflect"
	"strings"
	"testing"
)

func TestTheDatasourceListNamesNoAddressOrCredentialField(t *testing.T) {
	t.Parallel()
	var fields func(reflect.Type) []string
	fields = func(typ reflect.Type) []string {
		var names []string
		for i := range typ.NumField() {
			field := typ.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			switch {
			case name == "" && field.Anonymous && field.Type.Kind() == reflect.Struct:
				names = append(names, fields(field.Type)...)
			case name == "":
				names = append(names, field.Name)
			default:
				names = append(names, name)
			}
		}
		return names
	}
	for _, name := range fields(reflect.TypeFor[datasourceJSON]()) {
		for _, word := range []string{"url", "address", "user", "login", "password", "secret", "token", "key", "credential", "header", "tenant"} {
			if strings.Contains(strings.ToLower(name), word) {
				t.Errorf("the list field %q names %q, but the datasource list never returns an address or a credential", name, word)
			}
		}
	}
}
