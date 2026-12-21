package python

import "github.com/dejanradmanovic/event-spec/spec"

// PythonTypeMapper maps spec property types to Python type annotations.
type PythonTypeMapper struct{}

// NativeType returns the Python annotation for the given property.
func (PythonTypeMapper) NativeType(prop spec.PropertyDef) string {
	switch prop.Type {
	case spec.PropertyTypeString:
		return "str"
	case spec.PropertyTypeNumber:
		return "float"
	case spec.PropertyTypeInteger:
		return "int"
	case spec.PropertyTypeBoolean:
		return "bool"
	case spec.PropertyTypeObject:
		return "dict[str, object]"
	case spec.PropertyTypeArray:
		return "list[object]"
	default:
		return "object"
	}
}

// OptionalType returns the TypedDict annotation of an optional key: the key may be left out.
func (PythonTypeMapper) OptionalType(native string) string { return "NotRequired[" + native + "]" }
