// Package dbhelper 提供数据库层的共享小工具。
//
// 目前只有一个能力：算出「哪些列真的变了」。
//
// 为什么需要它：Gorm 的 Save 会把整行写回。
// 当同一行有第二个写者时（哪怕写的是不同的列），
// 后写的一方会把对方刚写的值覆盖回去——这就是「丢失更新」。
//
// 例：会话的 last_message_preview 由 TouchConversation 更新，
// 而 conversation.Update 用 Save 写回整行，
// 用户改一下置顶就会把刚更新的预览盖回旧值。
//
// 所以凡是「按字段局部更新」的接口，都应该：
//  1. 读出原对象
//  2. 在内存里改
//  3. 用本包算出真正变化的列
//  4. 只写这些列
//
// 用 Gorm 自己的 NamingStrategy 算列名（APIKeyCiphertext → api_key_ciphertext），
// 不自己实现命名规则——那是最容易出错的地方。
package dbhelper

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ChangedColumns 比较 original 与 updated 两个结构体，返回真正变化的列。
//
// model 必须是 updated 的指针类型（例如 &ModelConfig{}），
// 用来解析字段与数据库列名的对应关系。
//
// 永远跳过：
//   - 主键
//   - created_at（创建时间不该被更新覆盖）
//   - deleted_at（软删除标记由专门的接口管理）
//
// updated_at 会被算作变化列（autoUpdateTime 的语义就是「有变更就更新」），
// 但调用方如果想保留原值，可以自行从结果里去掉。
//
// 两个结构体类型必须一致，否则返回错误。
func ChangedColumns(db *gorm.DB, model any, original, updated any) (map[string]any, error) {
	if original == nil || updated == nil {
		return nil, fmt.Errorf("dbhelper: nil struct")
	}
	origVal := reflect.ValueOf(original)
	updVal := reflect.ValueOf(updated)
	// 先归一化：指针与值都接受。
	//
	// 调用方常见的两种写法都要支持：
	//   before := *cfg          （值拷贝，作为旧状态）
	//   before, after := &a, &b （两个指针）
	origVal = deref(origVal)
	updVal = deref(updVal)
	if origVal.Type() != updVal.Type() {
		return nil, fmt.Errorf("dbhelper: type mismatch %s vs %s", origVal.Type(), updVal.Type())
	}
	if origVal.Kind() != reflect.Struct {
		return nil, fmt.Errorf("dbhelper: expected struct, got %s", origVal.Kind())
	}

	fields, err := schemaFields(db, updated)
	if err != nil {
		return nil, err
	}

	out := make(map[string]any)
	for _, field := range fields {
		name := field.name
		if name == "" || field.skip {
			continue
		}
		origField := origVal.FieldByName(field.goName)
		updField := updVal.FieldByName(field.goName)
		if !origField.IsValid() || !updField.IsValid() {
			continue
		}
		if equalValues(origField, updField) {
			continue
		}
		out[name] = updField.Interface()
	}
	return out, nil
}

// deref 拆掉指针层，返回可比较的结构体值。
func deref(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return v
		}
		v = v.Elem()
	}
	return v
}

// schemaField 描述一个可写字段。
type schemaField struct {
	goName string
	name   string
	skip   bool
}

// schemaFields 解析结构体的字段 → 列名映射。
//
// 用 Gorm 的 DryRun + Statement 拿到真实列名，
// 不自己实现 NamingStrategy（APIKeyCiphertext / ModelID / IsDefault
// 这类字段的列名规则很容易写错）。
func schemaFields(db *gorm.DB, model any) ([]schemaField, error) {
	stmt := db.Session(&gorm.Session{DryRun: true, NewDB: true}).Model(model).Statement
	if err := stmt.Parse(model); err != nil {
		return nil, fmt.Errorf("dbhelper: parse schema: %w", err)
	}
	if stmt.Schema == nil {
		return nil, fmt.Errorf("dbhelper: schema not resolved")
	}
	out := make([]schemaField, 0, len(stmt.Schema.Fields))
	for _, f := range stmt.Schema.Fields {
		if f.DBName == "" {
			continue
		}
		skip := false
		switch f.DBName {
		case "id", "created_at", "deleted_at":
			// 主键与时间戳不该被局部更新覆盖。
			skip = true
		}
		if f.PrimaryKey {
			skip = true
		}
		out = append(out, schemaField{goName: f.Name, name: f.DBName, skip: skip})
	}
	return out, nil
}

// equalValues 比较两个字段值是否相等。
//
// 指针字段按「指向的值」比较：nil 与 nil 相同；
// 一个 nil 一个非 nil 不同。
func equalValues(a, b reflect.Value) bool {
	if a.Kind() == reflect.Ptr || b.Kind() == reflect.Ptr {
		if a.Kind() != b.Kind() {
			return false
		}
		if a.IsNil() && b.IsNil() {
			return true
		}
		if a.IsNil() != b.IsNil() {
			return false
		}
		return equalValues(a.Elem(), b.Elem())
	}
	if a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.String:
		return a.String() == b.String()
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		return a.Float() == b.Float()
	case reflect.Struct:
		// time.Time 这类结构体按值比较。
		if a.Type() == reflect.TypeOf(time.Time{}) {
			return a.Interface().(time.Time).Equal(b.Interface().(time.Time))
		}
		return reflect.DeepEqual(a.Interface(), b.Interface())
	default:
		return reflect.DeepEqual(a.Interface(), b.Interface())
	}
}

// ColumnName 返回结构体字段对应的数据库列名。
//
// 用于那些需要单独指定列名的场景（比如写审计日志）。
func ColumnName(db *gorm.DB, model any, goField string) (string, error) {
	fields, err := schemaFields(db, model)
	if err != nil {
		return "", err
	}
	for _, f := range fields {
		if strings.EqualFold(f.goName, goField) {
			return f.name, nil
		}
	}
	return "", fmt.Errorf("dbhelper: field %q not found", goField)
}
