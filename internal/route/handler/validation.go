package handler

import (
	"sync"

	"github.com/Template7/backend/internal/currency"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
)

var registerOnce sync.Once

// RegisterValidators adds the custom binding tags used by api/types:
//
//	currency: a supported currency name (internal/currency)
func RegisterValidators() {
	registerOnce.Do(func() {
		v, ok := binding.Validator.Engine().(*validator.Validate)
		if !ok {
			panic("gin validator is not go-playground/validator")
		}
		if err := v.RegisterValidation("currency", func(fl validator.FieldLevel) bool {
			_, ok := currency.Parse(fl.Field().String())
			return ok
		}); err != nil {
			panic(err)
		}
	})
}
