package extgen

import (
	"bytes"
	"fmt"
	"strconv"
)

var javaKeywords = map[string]bool{
	"_": true, "abstract": true, "assert": true, "boolean": true, "break": true, "byte": true, "case": true,
	"catch": true, "char": true, "class": true, "const": true, "continue": true, "default": true, "do": true,
	"double": true, "else": true, "enum": true, "extends": true, "false": true, "final": true, "finally": true,
	"float": true, "for": true, "goto": true, "if": true, "implements": true, "import": true, "instanceof": true,
	"int": true, "interface": true, "long": true, "native": true, "new": true, "null": true, "package": true,
	"private": true, "protected": true, "public": true, "return": true, "short": true, "static": true,
	"strictfp": true, "super": true, "switch": true, "synchronized": true, "this": true, "throw": true,
	"throws": true, "transient": true, "true": true, "try": true, "void": true, "volatile": true, "while": true,
}

func javaName(goName string) string {
	name := lowerCamel(goName)
	if javaKeywords[name] {
		return name + "_"
	}
	return name
}

// javaType returns the Java type; boxed selects the reference type for a
// primitive, as generics and nullable fields need.
func javaType(ref *typeRef, boxed bool) string {
	boxed = boxed || ref.nullable
	switch ref.kind {
	case kString:
		return "String"
	case kBool:
		return pick(boxed, "Boolean", "boolean")
	case kInt, kInt64, kUint, kUint32, kUint64:
		return pick(boxed, "Long", "long")
	case kInt32:
		return pick(boxed, "Integer", "int")
	case kBytes:
		return "byte[]"
	case kRaw:
		return "Object"
	case kFloat32:
		return pick(boxed, "Float", "float")
	case kFloat64:
		return pick(boxed, "Double", "double")
	case kList:
		return "List<" + javaType(ref.elem, true) + ">"
	case kMap:
		return "Map<String, " + javaType(ref.elem, true) + ">"
	}
	return ref.name
}

func pick(condition bool, yes, no string) string {
	if condition {
		return yes
	}
	return no
}

func primitive(ref *typeRef) bool {
	switch ref.kind {
	case kBool, kInt, kInt32, kInt64, kFloat32, kFloat64, kUint, kUint32, kUint64:
		return true
	}
	return false
}

// tolerant reports whether a required field of this kind decodes a missing
// or null value as empty, as Go encodes a nil slice, map or []byte.
func tolerant(ref *typeRef) bool {
	return ref.kind == kList || ref.kind == kMap || ref.kind == kBytes
}

// javaDecode returns an expression that decodes the Object expression src,
// which is never null; depth names nested lambda parameters.
func javaDecode(ref *typeRef, src string, depth int) string {
	value := ""
	switch ref.kind {
	case kString:
		value = "asString(" + src + ")"
	case kBool:
		value = "asBoolean(" + src + ")"
	case kInt, kInt64:
		value = "asLong(" + src + ")"
	case kInt32:
		value = "asInt(" + src + ")"
	case kFloat32:
		value = "asFloat(" + src + ")"
	case kFloat64:
		value = "asDouble(" + src + ")"
	case kUint, kUint64:
		value = "asUint64(" + src + ")"
	case kUint32:
		value = "asUint32(" + src + ")"
	case kBytes:
		value = "decodeBytes(" + src + ")"
	case kRaw:
		value = src
	case kEnum:
		if ref.enum.base == kString {
			value = ref.name + ".fromWire(asString(" + src + "))"
		} else {
			value = ref.name + ".fromWire(asLong(" + src + "))"
		}
	case kList:
		value = "decodeList(" + src + ", " + javaDecoder(ref.elem, depth) + ")"
	case kMap:
		value = "decodeMap(" + src + ", " + javaDecoder(ref.elem, depth) + ")"
	case kStruct:
		value = ref.name + ".fromJSON(asObject(" + src + "))"
	}
	return value
}

// javaDecoder returns a Decoder lambda for a list or map element.
func javaDecoder(ref *typeRef, depth int) string {
	parameter := "v" + strconv.Itoa(depth)
	body := javaDecode(ref, parameter, depth+1)
	if ref.nullable && ref.kind != kRaw {
		body = parameter + " == JSONObject.NULL ? null : " + body
	}
	return parameter + " -> " + body
}

// javaEncode returns an expression that encodes value, which is never null,
// to an object JSONObject.put accepts.
func javaEncode(ref *typeRef, value string, depth int) string {
	switch ref.kind {
	case kList:
		return "encodeList(" + value + ", " + javaEncoder(ref.elem, depth) + ")"
	case kMap:
		return "encodeMap(" + value + ", " + javaEncoder(ref.elem, depth) + ")"
	case kStruct:
		return value + ".toJSON()"
	case kBytes:
		return "encodeBytes(" + value + ")"
	case kEnum:
		return value + ".wireValue"
	}
	return value
}

func javaEncoder(ref *typeRef, depth int) string {
	parameter := "v" + strconv.Itoa(depth)
	return parameter + " -> " + parameter + " == null ? JSONObject.NULL : " + javaEncode(ref, parameter, depth+1)
}

func (g *generator) java() []byte {
	var b bytes.Buffer
	b.WriteString(g.header())
	fmt.Fprintf(&b, "\npackage %s;\n\n", g.javaPackage)
	for _, imported := range []string{"java.util.ArrayList", "java.util.Iterator", "java.util.LinkedHashMap", "java.util.List", "java.util.Map", "org.json.JSONArray", "org.json.JSONException", "org.json.JSONObject"} {
		fmt.Fprintf(&b, "import %s;\n", imported)
	}
	fmt.Fprintf(&b, "\n/**\n * Wire types for Go package %s. Field names, JSON keys and optionality\n", g.pkg.name)
	b.WriteString(" * follow the Go structs' json tags. An optional field is null when absent.\n */\n")
	fmt.Fprintf(&b, "public final class %s {\n", g.namespace)
	fmt.Fprintf(&b, "    private %s() {}\n", g.namespace)
	for _, enum := range g.pkg.enums {
		wire := "String"
		if enum.base != kString {
			wire = "long"
		}
		fmt.Fprintf(&b, "\n    public enum %s {\n", enum.name)
		for index, value := range enum.values {
			end := ","
			if index == len(enum.values)-1 {
				end = ";"
			}
			literal := strconv.FormatInt(value.number, 10) + "L"
			if enum.base == kString {
				literal = javaString(value.text)
			}
			fmt.Fprintf(&b, "        %s(%s)%s\n", constantCase(enum, value), literal, end)
		}
		fmt.Fprintf(&b, "\n        public final %s wireValue;\n\n", wire)
		fmt.Fprintf(&b, "        %s(%s wireValue) {\n            this.wireValue = wireValue;\n        }\n\n", enum.name, wire)
		fmt.Fprintf(&b, "        public static %s fromWire(%s value) throws JSONException {\n", enum.name, wire)
		match := "entry.wireValue == value"
		if enum.base == kString {
			match = "entry.wireValue.equals(value)"
		}
		fmt.Fprintf(&b, "            for (%s entry : values()) if (%s) return entry;\n", enum.name, match)
		fmt.Fprintf(&b, "            throw new JSONException(\"unknown %s \" + value);\n        }\n    }\n", enum.name)
	}
	for _, s := range g.pkg.structs {
		fmt.Fprintf(&b, "\n    public static final class %s {\n", s.name)
		for _, f := range s.fields {
			fmt.Fprintf(&b, "        public %s %s;\n", javaType(f.ref, f.optional), javaName(f.goName))
		}
		if len(s.fields) > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "        public static %s fromJSON(JSONObject json) throws JSONException {\n", s.name)
		fmt.Fprintf(&b, "            %s result = new %s();\n", s.name, s.name)
		for _, f := range s.fields {
			name, key := javaName(f.goName), strconv.Quote(f.key)
			switch {
			case f.optional:
				fmt.Fprintf(&b, "            result.%s = optional(json, %s, %s);\n", name, key, javaDecoder(&typeRef{kind: f.ref.kind, elem: f.ref.elem, name: f.ref.name, enum: f.ref.enum}, 0))
			case tolerant(f.ref):
				fmt.Fprintf(&b, "            result.%s = %s;\n", name, javaDecode(f.ref, "json.opt("+key+")", 0))
			case f.ref.kind == kRaw:
				fmt.Fprintf(&b, "            result.%s = requiredRaw(json, %s);\n", name, key)
			default:
				fmt.Fprintf(&b, "            result.%s = %s;\n", name, javaDecode(f.ref, "required(json, "+key+")", 0))
			}
		}
		b.WriteString("            return result;\n        }\n\n")
		b.WriteString("        public JSONObject toJSON() throws JSONException {\n")
		b.WriteString("            JSONObject json = new JSONObject();\n")
		for _, f := range s.fields {
			name, key := "this."+javaName(f.goName), strconv.Quote(f.key)
			if !f.optional && primitive(f.ref) {
				fmt.Fprintf(&b, "            json.put(%s, %s);\n", key, name)
				continue
			}
			if !f.optional && f.ref.kind == kRaw {
				fmt.Fprintf(&b, "            json.put(%s, %s == null ? JSONObject.NULL : %s);\n", key, name, name)
				continue
			}
			fmt.Fprintf(&b, "            if (%s != null) json.put(%s, %s);\n", name, key, javaEncode(f.ref, name, 0))
		}
		b.WriteString("            return json;\n        }\n    }\n")
	}
	b.WriteString(javaHelpers)
	if g.pkg.uses(kUint) || g.pkg.uses(kUint32) || g.pkg.uses(kUint64) {
		b.WriteString(javaUnsignedHelpers)
	}
	if g.pkg.uses(kBytes) {
		b.WriteString(javaBytesHelpers)
	}
	if g.pkg.uses(kRaw) {
		b.WriteString(javaRawHelpers)
	}
	b.WriteString("}\n")
	return b.Bytes()
}

// javaString quotes text as a Java or Kotlin string literal.
func javaString(text string) string {
	var b bytes.Buffer
	b.WriteByte('"')
	for _, r := range text {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '$':
			// Kotlin would start a template; \u0024 means $ in both languages.
			b.WriteString(`\u0024`)
		case r < 0x20 || r == 0x7f || r > 0xffff:
			if r > 0xffff {
				r -= 0x10000
				fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
				continue
			}
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

const javaHelpers = `
    private interface Decoder<T> {
        T decode(Object value) throws JSONException;
    }

    private interface Encoder<T> {
        Object encode(T value) throws JSONException;
    }

    private static Object required(JSONObject json, String key) throws JSONException {
        Object value = json.opt(key);
        if (value == null || value == JSONObject.NULL) throw new JSONException("missing " + key);
        return value;
    }

    private static <T> T optional(JSONObject json, String key, Decoder<T> decoder) throws JSONException {
        Object value = json.opt(key);
        return value == null || value == JSONObject.NULL ? null : decoder.decode(value);
    }

    private static String asString(Object value) throws JSONException {
        if (value instanceof String) return (String) value;
        throw new JSONException("expected a string");
    }

    private static boolean asBoolean(Object value) throws JSONException {
        if (value instanceof Boolean) return (Boolean) value;
        throw new JSONException("expected a boolean");
    }

    private static Number asNumber(Object value) throws JSONException {
        if (value instanceof Number) return (Number) value;
        throw new JSONException("expected a number");
    }

    private static long asLong(Object value) throws JSONException {
        Number number = asNumber(value);
        double real = number.doubleValue();
        if ((number instanceof Double || number instanceof Float) && (real != Math.rint(real) || Double.isInfinite(real))) {
            throw new JSONException("expected an integer");
        }
        if (!(number instanceof Long || number instanceof Integer) && (real >= 0x1p63 || real < -0x1p63)) {
            throw new JSONException("integer out of range");
        }
        return number.longValue();
    }

    private static int asInt(Object value) throws JSONException {
        long number = asLong(value);
        if (number < Integer.MIN_VALUE || number > Integer.MAX_VALUE) throw new JSONException("integer out of range");
        return (int) number;
    }

    private static float asFloat(Object value) throws JSONException {
        return asNumber(value).floatValue();
    }

    private static double asDouble(Object value) throws JSONException {
        return asNumber(value).doubleValue();
    }

    private static JSONObject asObject(Object value) throws JSONException {
        if (value instanceof JSONObject) return (JSONObject) value;
        throw new JSONException("expected an object");
    }

    /** Decodes a JSON array; a missing or null value is an empty list. */
    private static <T> List<T> decodeList(Object value, Decoder<T> item) throws JSONException {
        List<T> list = new ArrayList<>();
        if (value == null || value == JSONObject.NULL) return list;
        if (!(value instanceof JSONArray)) throw new JSONException("expected an array");
        JSONArray array = (JSONArray) value;
        for (int index = 0; index < array.length(); index++) list.add(item.decode(array.get(index)));
        return list;
    }

    /** Decodes a JSON object as a map; a missing or null value is an empty map. */
    private static <T> Map<String, T> decodeMap(Object value, Decoder<T> item) throws JSONException {
        Map<String, T> map = new LinkedHashMap<>();
        if (value == null || value == JSONObject.NULL) return map;
        JSONObject object = asObject(value);
        for (Iterator<String> keys = object.keys(); keys.hasNext(); ) {
            String key = keys.next();
            map.put(key, item.decode(object.get(key)));
        }
        return map;
    }

    private static <T> JSONArray encodeList(List<T> list, Encoder<T> item) throws JSONException {
        JSONArray array = new JSONArray();
        for (T value : list) array.put(item.encode(value));
        return array;
    }

    private static <T> JSONObject encodeMap(Map<String, T> map, Encoder<T> item) throws JSONException {
        JSONObject object = new JSONObject();
        for (Map.Entry<String, T> entry : map.entrySet()) object.put(entry.getKey(), item.encode(entry.getValue()));
        return object;
    }
`

const javaUnsignedHelpers = `
    private static long asUint32(Object value) throws JSONException {
        long number = asLong(value);
        if (number < 0 || number > 0xffffffffL) throw new JSONException("unsigned integer out of range");
        return number;
    }

    private static long asUint64(Object value) throws JSONException {
        long number = asLong(value);
        if (number < 0) throw new JSONException("unsigned integer out of range");
        return number;
    }
`

const javaBytesHelpers = `
    private static final char[] BASE64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();

    /** Encodes bytes as standard base64 with padding, as Go's encoding/json does. */
    private static String encodeBytes(byte[] bytes) {
        StringBuilder out = new StringBuilder((bytes.length + 2) / 3 * 4);
        for (int index = 0; index < bytes.length; index += 3) {
            int chunk = (bytes[index] & 0xff) << 16;
            if (index + 1 < bytes.length) chunk |= (bytes[index + 1] & 0xff) << 8;
            if (index + 2 < bytes.length) chunk |= bytes[index + 2] & 0xff;
            out.append(BASE64[chunk >> 18 & 63]).append(BASE64[chunk >> 12 & 63]);
            out.append(index + 1 < bytes.length ? BASE64[chunk >> 6 & 63] : '=');
            out.append(index + 2 < bytes.length ? BASE64[chunk & 63] : '=');
        }
        return out.toString();
    }

    /** Decodes standard base64 with padding; a missing or null value is empty. */
    private static byte[] decodeBytes(Object value) throws JSONException {
        if (value == null || value == JSONObject.NULL) return new byte[0];
        String text = asString(value);
        int padding = text.endsWith("==") ? 2 : text.endsWith("=") ? 1 : 0;
        if (text.length() % 4 != 0) throw new JSONException("invalid base64");
        byte[] bytes = new byte[text.length() / 4 * 3 - padding];
        int length = 0;
        for (int index = 0; index < text.length(); index += 4) {
            int chunk = 0;
            for (int offset = 0; offset < 4; offset++) {
                boolean pad = index + 4 == text.length() && offset >= 4 - padding;
                chunk = chunk << 6 | (pad ? 0 : base64Digit(text.charAt(index + offset)));
            }
            for (int shift = 16; shift >= 0 && length < bytes.length; shift -= 8) bytes[length++] = (byte) (chunk >> shift);
        }
        return bytes;
    }

    private static int base64Digit(char c) throws JSONException {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        throw new JSONException("invalid base64");
    }
`

const javaRawHelpers = `
    /** Returns a present value as is, including JSONObject.NULL. */
    private static Object requiredRaw(JSONObject json, String key) throws JSONException {
        Object value = json.opt(key);
        if (value == null) throw new JSONException("missing " + key);
        return value;
    }
`
