package aitools

import (
	"reflect"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/probe"
)

// nestedRequestTypes are the Go types behind request fields the contracts
// only call "object" (audit 2026-12-05: probe.checkCreate's spec gave the
// model nothing to fill in). The catalog shows their fields.
var nestedRequestTypes = map[string]map[string]reflect.Type{
	"V8ProbeCheckInput": {"spec": reflect.TypeOf(probe.Spec{}), "rules": reflect.TypeOf(probe.Rules{}), "maintenance": reflect.TypeOf(probe.Window{})},
	"V8ProbeTestInput":  {"spec": reflect.TypeOf(probe.Spec{})},
}

// nestedFieldNotes add what a type cannot say: allowed values and units.
var nestedFieldNotes = map[string]string{
	"spec.kind":               "http | ws | grpc | tcp | udp | ping | dns | ssl | domain | heartbeat | pollution；只做一次的查询：trace | icp | ip",
	"spec.target":             "http/ws/grpc 填完整 URL；其余填主机名或 IP",
	"spec.method":             "GET | HEAD | POST | PUT | PATCH | DELETE | OPTIONS",
	"spec.headers":            "每项 \"Name: value\"",
	"spec.expectStatus":       "默认 2xx,3xx；也可写具体状态码 200,301",
	"spec.recordType":         "A | AAAA | CNAME | MX | TXT | NS",
	"spec.timeout":            "每个节点的超时秒数",
	"spec.assertions":         "每项 {source: json|header|body|time, path, op: eq|ne|contains|notContains|exists|absent|gt|lt|regex, value}",
	"spec.steps":              "主请求之前的步骤（如登录取 token），每项 {name, method, url, headers, body, expectStatus, assertions, extract}；仅面板节点",
	"rules.quorum":            "majority | any | all：多少节点失败才算这次失败",
	"rules.failCount":         "连续失败几次才产生事件，默认 2",
	"rules.latencyMs":         "中位延迟超过这个毫秒数算慢",
	"rules.certDays":          "证书或域名在这些天内到期就提醒",
	"maintenance.days":        "0=周日 … 6=周六，空表示每天",
	"maintenance.start":       "HH:MM",
	"maintenance.end":         "HH:MM；不晚于 start 表示次日结束",
	"rules.availability":      "可用率低于这个百分比就提醒",
	"rules.notify":            "通知方式",
	"rules.channels":          "通知渠道 ID 列表",
	"spec.insecureSkipVerify": "允许自签名证书",
}

// nestedBody describes the object fields of a request schema, one level of
// structs deep inside them, as "name": "type — note".
func nestedBody(request string) map[string]any {
	types := nestedRequestTypes[request]
	if len(types) == 0 {
		return nil
	}
	out := map[string]any{}
	for field, typ := range types {
		out[field] = describeStruct(field, typ, 1)
	}
	return out
}

func describeStruct(prefix string, typ reflect.Type, depth int) map[string]any {
	out := map[string]any{}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		name, opts, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" || !field.IsExported() {
			continue
		}
		text := nestedTypeName(field.Type)
		if !strings.Contains(opts, "omitempty") && field.Type.Kind() != reflect.Bool {
			text += "（必填）"
		} else {
			text += "?"
		}
		if note := nestedFieldNotes[prefix+"."+name]; note != "" {
			text += " — " + note
		}
		out[name] = text
	}
	return out
}

func nestedTypeName(typ reflect.Type) string {
	switch typ.Kind() {
	case reflect.Pointer:
		return nestedTypeName(typ.Elem())
	case reflect.Slice:
		return nestedTypeName(typ.Elem()) + "[]"
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Int32:
		return "integer"
	case reflect.Float64, reflect.Float32:
		return "number"
	case reflect.Struct:
		if typ == reflect.TypeOf(time.Time{}) {
			return "string(RFC3339)"
		}
		return "object"
	}
	return typ.Kind().String()
}
