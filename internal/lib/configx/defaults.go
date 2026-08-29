package configx

import (
	"reflect"
)

type Defaulter interface {
	Default()
}

func ApplyDefaults(v any) {
	if v == nil {
		return
	}
	rv := reflect.ValueOf(v)
	applyDefaultsValue(rv)
}

func applyDefaultsValue(v reflect.Value) {
	if !v.IsValid() {
		return
	}

	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		applyDefaultsValue(v.Elem())
		return

	case reflect.Pointer:
		if v.IsNil() {
			if v.Type().Elem().Kind() == reflect.Struct {
				v.Set(reflect.New(v.Type().Elem()))
			} else {
				return
			}
		}
		if v.CanInterface() {
			if d, ok := v.Interface().(Defaulter); ok {
				d.Default()
			}
		}
		applyDefaultsValue(v.Elem())
		return
	}

	if v.Kind() != reflect.Struct {
		return
	}

	if v.CanAddr() && v.Addr().CanInterface() {
		if d, ok := v.Addr().Interface().(Defaulter); ok {
			d.Default()
		}
	}

	t := v.Type()
	for i := range v.NumField() {
		f := v.Field(i)
		ft := t.Field(i)

		if ft.PkgPath != "" {
			continue
		}

		applyDefaultsValue(f)
	}
}
