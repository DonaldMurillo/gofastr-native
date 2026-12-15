package extgen

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// kotlinKeywords are Kotlin's hard keywords, which need backticks as names.
var kotlinKeywords = map[string]bool{
	"as": true, "break": true, "class": true, "continue": true, "do": true, "else": true, "false": true,
	"for": true, "fun": true, "if": true, "in": true, "interface": true, "is": true, "null": true,
	"object": true, "package": true, "return": true, "super": true, "this": true, "throw": true,
	"true": true, "try": true, "typealias": true, "typeof": true, "val": true, "var": true,
	"when": true, "while": true,
}

func kotlinName(goName string) string {
	name := lowerCamel(goName)
	if kotlinKeywords[name] {
		return "`" + name + "`"
	}
	return name
}

// kotlinType spells ref, with ? when it was reached through a pointer.
func kotlinType(ref *typeRef) string {
	var base string
	switch ref.kind {
	case kString:
		base = "String"
	case kBool:
		base = "Boolean"
	case kInt, kInt64, kUint, kUint32, kUint64:
		base = "Long"
	case kInt32:
		base = "Int"
	case kFloat32:
		base = "Float"
	case kFloat64:
		base = "Double"
	case kBytes:
		base = "ByteArray"
	case kRaw:
		base = "Any"
	case kList:
		base = "List<" + kotlinType(ref.elem) + ">"
	case kMap:
		base = "Map<String, " + kotlinType(ref.elem) + ">"
	default:
		base = ref.name
	}
	if ref.nullable {
		return base + "?"
	}
	return base
}

// kotlinFieldType is the property type: an optional field is nullable.
func kotlinFieldType(f field) string {
	ref := *f.ref
	ref.nullable = false
	if f.optional {
		return kotlinType(&ref) + "?"
	}
	return kotlinType(&ref)
}

// kotlinDecode returns an expression that decodes the non-null Any
// expression src.
func kotlinDecode(ref *typeRef, src string, depth int) string {
	switch ref.kind {
	case kString:
		return "asString(" + src + ")"
	case kBool:
		return "asBoolean(" + src + ")"
	case kInt, kInt64:
		return "asLong(" + src + ")"
	case kInt32:
		return "asInt(" + src + ")"
	case kFloat32:
		return "asFloat(" + src + ")"
	case kFloat64:
		return "asDouble(" + src + ")"
	case kUint, kUint64:
		return "asUint64(" + src + ")"
	case kUint32:
		return "asUint32(" + src + ")"
	case kBytes:
		return "decodeBytes(" + src + ")"
	case kRaw:
		return src
	case kEnum:
		if ref.enum.base == kString {
			return ref.name + ".fromWire(asString(" + src + "))"
		}
		return ref.name + ".fromWire(asLong(" + src + "))"
	case kList:
		return "decodeList(" + src + ") " + kotlinDecoder(ref.elem, depth)
	case kMap:
		return "decodeMap(" + src + ") " + kotlinDecoder(ref.elem, depth)
	}
	return ref.name + ".fromJSON(asObject(" + src + "))"
}

// kotlinDecoder returns a lambda that decodes a list or map element.
func kotlinDecoder(ref *typeRef, depth int) string {
	parameter := "v" + strconv.Itoa(depth)
	body := kotlinDecode(ref, parameter, depth+1)
	if ref.nullable && ref.kind != kRaw {
		body = "if (" + parameter + " == JSONObject.NULL) null else " + body
	}
	return "{ " + parameter + " -> " + body + " }"
}

// kotlinEncode returns an expression that encodes the non-null value to an
// object JSONObject.put accepts.
func kotlinEncode(ref *typeRef, value string, depth int) string {
	switch ref.kind {
	case kList:
		return "encodeList(" + value + ") " + kotlinEncoder(ref.elem, depth)
	case kMap:
		return "encodeMap(" + value + ") " + kotlinEncoder(ref.elem, depth)
	case kStruct:
		return value + ".toJSON()"
	case kBytes:
		return "encodeBytes(" + value + ")"
	case kEnum:
		return value + ".wireValue"
	case kFloat32:
		return value + ".toDouble()"
	}
	return value
}

func kotlinEncoder(ref *typeRef, depth int) string {
	parameter := "v" + strconv.Itoa(depth)
	body := kotlinEncode(ref, parameter, depth+1)
	if ref.nullable {
		body = "if (" + parameter + " == null) JSONObject.NULL else " + body
	}
	return "{ " + parameter + " -> " + body + " }"
}

func (g *generator) kotlin() []byte {
	var b bytes.Buffer
	b.WriteString(g.header())
	fmt.Fprintf(&b, "\npackage %s\n\n", g.javaPackage)
	for _, imported := range []string{"org.json.JSONArray", "org.json.JSONException", "org.json.JSONObject"} {
		fmt.Fprintf(&b, "import %s\n", imported)
	}
	fmt.Fprintf(&b, "\n/**\n * Wire types for Go package %s. Property names, JSON keys and optionality\n", g.pkg.name)
	b.WriteString(" * follow the Go structs' json tags. An optional property is null when absent.\n */\n")
	fmt.Fprintf(&b, "object %s {\n", g.namespace)
	first := true
	section := func() {
		if !first {
			b.WriteString("\n")
		}
		first = false
	}
	for _, enum := range g.pkg.enums {
		section()
		wire, literal := "String", func(value enumValue) string { return javaString(value.text) }
		if enum.base != kString {
			wire, literal = "Long", func(value enumValue) string { return strconv.FormatInt(value.number, 10) + "L" }
		}
		fmt.Fprintf(&b, "    enum class %s(val wireValue: %s) {\n", enum.name, wire)
		for index, value := range enum.values {
			end := ","
			if index == len(enum.values)-1 {
				end = ";"
			}
			fmt.Fprintf(&b, "        %s(%s)%s\n", constantCase(enum, value), literal(value), end)
		}
		b.WriteString("\n        companion object {\n            @JvmStatic\n            @Throws(JSONException::class)\n")
		fmt.Fprintf(&b, "            fun fromWire(value: %s): %s =\n", wire, enum.name)
		fmt.Fprintf(&b, "                values().firstOrNull { it.wireValue == value } ?: throw JSONException(\"unknown %s $value\")\n", enum.name)
		b.WriteString("        }\n    }\n")
	}
	for _, s := range g.pkg.structs {
		section()
		g.kotlinStruct(&b, s)
	}
	b.WriteString(kotlinHelpers)
	if g.pkg.uses(kUint) || g.pkg.uses(kUint32) || g.pkg.uses(kUint64) {
		b.WriteString(kotlinUnsignedHelpers)
	}
	if g.pkg.uses(kBytes) {
		b.WriteString(kotlinBytesHelpers)
	}
	if g.pkg.uses(kRaw) {
		b.WriteString(kotlinRawHelpers)
	}
	b.WriteString("}\n")
	return b.Bytes()
}

func (g *generator) kotlinStruct(b *bytes.Buffer, s *structType) {
	if len(s.fields) == 0 {
		// A data class needs a property; an empty struct is a plain class.
		fmt.Fprintf(b, "    class %s {\n", s.name)
		b.WriteString("        @Throws(JSONException::class)\n        fun toJSON(): JSONObject = JSONObject()\n\n")
		fmt.Fprintf(b, "        override fun equals(other: Any?): Boolean = other is %s\n\n", s.name)
		b.WriteString("        override fun hashCode(): Int = 0\n\n")
		b.WriteString("        companion object {\n            @JvmStatic\n            @Throws(JSONException::class)\n")
		fmt.Fprintf(b, "            fun fromJSON(json: JSONObject): %s = %s()\n        }\n    }\n", s.name, s.name)
		return
	}
	fmt.Fprintf(b, "    data class %s(\n", s.name)
	for _, f := range s.fields {
		if f.optional {
			fmt.Fprintf(b, "        val %s: %s = null,\n", kotlinName(f.goName), kotlinFieldType(f))
		} else {
			fmt.Fprintf(b, "        val %s: %s,\n", kotlinName(f.goName), kotlinFieldType(f))
		}
	}
	b.WriteString("    ) {\n")
	b.WriteString("        @Throws(JSONException::class)\n        fun toJSON(): JSONObject {\n            val json = JSONObject()\n")
	for _, f := range s.fields {
		name, key := "this."+kotlinName(f.goName), javaString(f.key)
		value := *f.ref
		value.nullable = false
		if f.optional {
			fmt.Fprintf(b, "            %s?.let { json.put(%s, %s) }\n", name, key, kotlinEncode(&value, "it", 0))
		} else {
			fmt.Fprintf(b, "            json.put(%s, %s)\n", key, kotlinEncode(&value, name, 0))
		}
	}
	b.WriteString("            return json\n        }\n")
	if hasBytes(s) {
		// ByteArray compares by identity; compare the bytes instead.
		var equal, hash []string
		for _, f := range s.fields {
			name := kotlinName(f.goName)
			if f.ref.kind == kBytes {
				equal = append(equal, name+".contentEquals(other."+name+")")
				hash = append(hash, name+".contentHashCode()")
			} else {
				equal = append(equal, name+" == other."+name)
				hash = append(hash, name+".hashCode()")
			}
		}
		fmt.Fprintf(b, "\n        override fun equals(other: Any?): Boolean =\n            other is %s && %s\n", s.name, strings.Join(equal, " && "))
		b.WriteString("\n        override fun hashCode(): Int {\n            var result = 17\n")
		for _, expression := range hash {
			fmt.Fprintf(b, "            result = 31 * result + %s\n", expression)
		}
		b.WriteString("            return result\n        }\n")
	}
	b.WriteString("\n        companion object {\n            @JvmStatic\n            @Throws(JSONException::class)\n")
	fmt.Fprintf(b, "            fun fromJSON(json: JSONObject): %s = %s(\n", s.name, s.name)
	for _, f := range s.fields {
		name, key := kotlinName(f.goName), javaString(f.key)
		value := *f.ref
		value.nullable = false
		var decode string
		switch {
		case f.optional:
			decode = "optional(json, " + key + ") " + kotlinDecoder(&value, 0)
		case tolerant(f.ref):
			decode = kotlinDecode(f.ref, "json.opt("+key+")", 0)
		case f.ref.kind == kRaw:
			decode = "requiredRaw(json, " + key + ")"
		default:
			decode = kotlinDecode(f.ref, "required(json, "+key+")", 0)
		}
		fmt.Fprintf(b, "                %s = %s,\n", name, decode)
	}
	b.WriteString("            )\n        }\n    }\n")
}

// hasBytes reports whether a struct has a []byte field.
func hasBytes(s *structType) bool {
	for _, f := range s.fields {
		if f.ref.kind == kBytes {
			return true
		}
	}
	return false
}

const kotlinHelpers = `
    private fun required(json: JSONObject, key: String): Any {
        val value = json.opt(key)
        if (value == null || value == JSONObject.NULL) throw JSONException("missing $key")
        return value
    }

    private fun <T> optional(json: JSONObject, key: String, decoder: (Any) -> T): T? {
        val value = json.opt(key)
        return if (value == null || value == JSONObject.NULL) null else decoder(value)
    }

    private fun asString(value: Any): String = value as? String ?: throw JSONException("expected a string")

    private fun asBoolean(value: Any): Boolean = value as? Boolean ?: throw JSONException("expected a boolean")

    private fun asNumber(value: Any): Number = value as? Number ?: throw JSONException("expected a number")

    private fun asLong(value: Any): Long {
        val number = asNumber(value)
        val real = number.toDouble()
        if ((number is Double || number is Float) && (real != Math.rint(real) || real.isInfinite())) {
            throw JSONException("expected an integer")
        }
        if (!(number is Long || number is Int) && (real >= 9.223372036854775807E18 || real < -9.223372036854775807E18)) {
            throw JSONException("integer out of range")
        }
        return number.toLong()
    }

    private fun asInt(value: Any): Int {
        val number = asLong(value)
        if (number < Int.MIN_VALUE || number > Int.MAX_VALUE) throw JSONException("integer out of range")
        return number.toInt()
    }

    private fun asFloat(value: Any): Float = asNumber(value).toFloat()

    private fun asDouble(value: Any): Double = asNumber(value).toDouble()

    private fun asObject(value: Any): JSONObject = value as? JSONObject ?: throw JSONException("expected an object")

    /** Decodes a JSON array; a missing or null value is an empty list. */
    private fun <T> decodeList(value: Any?, item: (Any) -> T): List<T> {
        if (value == null || value == JSONObject.NULL) return emptyList()
        val array = value as? JSONArray ?: throw JSONException("expected an array")
        return List(array.length()) { index -> item(array.get(index)) }
    }

    /** Decodes a JSON object as a map; a missing or null value is an empty map. */
    private fun <T> decodeMap(value: Any?, item: (Any) -> T): Map<String, T> {
        if (value == null || value == JSONObject.NULL) return emptyMap()
        val obj = asObject(value)
        val map = LinkedHashMap<String, T>()
        for (key in obj.keys()) map[key] = item(obj.get(key))
        return map
    }

    private fun <T> encodeList(list: List<T>, item: (T) -> Any): JSONArray {
        val array = JSONArray()
        for (value in list) array.put(item(value))
        return array
    }

    private fun <T> encodeMap(map: Map<String, T>, item: (T) -> Any): JSONObject {
        val obj = JSONObject()
        for ((key, value) in map) obj.put(key, item(value))
        return obj
    }
`

const kotlinUnsignedHelpers = `
    private fun asUint32(value: Any): Long {
        val number = asLong(value)
        if (number < 0 || number > 0xffffffffL) throw JSONException("unsigned integer out of range")
        return number
    }

    private fun asUint64(value: Any): Long {
        val number = asLong(value)
        if (number < 0) throw JSONException("unsigned integer out of range")
        return number
    }
`

const kotlinBytesHelpers = `
    private const val BASE64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

    /** Encodes bytes as standard base64 with padding, as Go's encoding/json does. */
    private fun encodeBytes(bytes: ByteArray): String {
        val out = StringBuilder((bytes.size + 2) / 3 * 4)
        var index = 0
        while (index < bytes.size) {
            var chunk = (bytes[index].toInt() and 0xff) shl 16
            if (index + 1 < bytes.size) chunk = chunk or ((bytes[index + 1].toInt() and 0xff) shl 8)
            if (index + 2 < bytes.size) chunk = chunk or (bytes[index + 2].toInt() and 0xff)
            out.append(BASE64[(chunk shr 18) and 63]).append(BASE64[(chunk shr 12) and 63])
            out.append(if (index + 1 < bytes.size) BASE64[(chunk shr 6) and 63] else '=')
            out.append(if (index + 2 < bytes.size) BASE64[chunk and 63] else '=')
            index += 3
        }
        return out.toString()
    }

    /** Decodes standard base64 with padding; a missing or null value is empty. */
    private fun decodeBytes(value: Any?): ByteArray {
        if (value == null || value == JSONObject.NULL) return ByteArray(0)
        val text = asString(value)
        val padding = if (text.endsWith("==")) 2 else if (text.endsWith("=")) 1 else 0
        if (text.length % 4 != 0) throw JSONException("invalid base64")
        val bytes = ByteArray(text.length / 4 * 3 - padding)
        var length = 0
        var index = 0
        while (index < text.length) {
            var chunk = 0
            for (offset in 0 until 4) {
                val pad = index + 4 == text.length && offset >= 4 - padding
                chunk = (chunk shl 6) or (if (pad) 0 else base64Digit(text[index + offset]))
            }
            var shift = 16
            while (shift >= 0 && length < bytes.size) {
                bytes[length++] = (chunk shr shift).toByte()
                shift -= 8
            }
            index += 4
        }
        return bytes
    }

    private fun base64Digit(c: Char): Int = when (c) {
        in 'A'..'Z' -> c - 'A'
        in 'a'..'z' -> c - 'a' + 26
        in '0'..'9' -> c - '0' + 52
        '+' -> 62
        '/' -> 63
        else -> throw JSONException("invalid base64")
    }
`

const kotlinRawHelpers = `
    /** Returns a present value as is, including JSONObject.NULL. */
    private fun requiredRaw(json: JSONObject, key: String): Any =
        json.opt(key) ?: throw JSONException("missing $key")
`
