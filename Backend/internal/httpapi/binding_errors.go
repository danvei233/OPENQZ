package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

func bindingFailure(c *gin.Context, target any, err error) {
	var fields validator.ValidationErrors
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &fields) && len(fields) > 0:
		f := fields[0]
		name := f.StructField()
		t := reflect.TypeOf(target)
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			if field, ok := t.FieldByName(name); ok {
				if tag, _, _ := strings.Cut(field.Tag.Get("json"), ","); tag != "" && tag != "-" {
					name = tag
				}
			}
		}
		hint := "格式有误，请检查填写的内容"
		switch f.Tag() {
		case "required":
			hint = "为必填项，请提供有效值"
		case "oneof":
			hint = "可选值为 " + strings.Join(strings.Fields(f.Param()), "、")
		case "min", "max", "gte", "lte":
			label := "数值"
			switch f.Kind() {
			case reflect.String:
				label = "字符数"
			case reflect.Map, reflect.Slice, reflect.Array:
				label = "项目数"
			}
			bound := "最多为"
			if f.Tag() == "min" || f.Tag() == "gte" {
				bound = "至少为"
			}
			hint = label + bound + " " + f.Param()
		case "email":
			hint = "请填写有效的邮箱地址"
		}
		apiFailure(c, 400, "INVALID_FIELD", fmt.Sprintf("字段 %s：%s。", name, hint))
	case errors.As(err, &typ):
		label := "请求体"
		if typ.Field != "" {
			label = "字段 " + typ.Field
		}
		expected := "符合接口定义的 JSON 值"
		switch typ.Type.Kind() {
		case reflect.String:
			expected = "字符串"
		case reflect.Bool:
			expected = "布尔值 true 或 false"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			expected = "整数"
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			expected = fmt.Sprintf("0 到 %d 之间的整数", uint64(1)<<typ.Type.Bits()-1)
		case reflect.Float32, reflect.Float64:
			expected = "数字"
		case reflect.Slice, reflect.Array:
			expected = "数组"
		case reflect.Map, reflect.Struct:
			expected = "JSON 对象"
		}
		apiFailure(c, 400, "INVALID_FIELD", label+"类型或取值范围有误，请提供"+expected+"。")
	case errors.Is(err, io.EOF):
		apiFailure(c, http.StatusBadRequest, "INVALID_JSON", "请求体为空，请提交 JSON 数据。")
	default:
		apiFailure(c, http.StatusBadRequest, "INVALID_JSON", "JSON 格式有误，请检查引号、逗号及括号是否完整。")
	}
}
