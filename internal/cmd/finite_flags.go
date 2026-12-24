package cmd

import (
	"fmt"
	"math"
	"reflect"

	"github.com/alecthomas/kong"
)

func isFiniteNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func finiteFloatMapper() kong.Mapper {
	decoder := kong.NewRegistry().RegisterDefaults().ForType(reflect.TypeFor[float64]())
	return kong.MapperFunc(func(ctx *kong.DecodeContext, target reflect.Value) error {
		if err := decoder.Decode(ctx, target); err != nil {
			return err
		}
		if !isFiniteNumber(target.Float()) {
			return fmt.Errorf("invalid number %q", fmt.Sprint(target.Float()))
		}
		return nil
	})
}
