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
	case kInt, kInt64:
		return pick(boxed, "Long", "long")
	case kInt32:
		return pick(boxed, "Integer", "int")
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
	case kBool, kInt, kInt32, kInt64, kFloat32, kFloat64:
		return true
	}
	return false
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
	if ref.nullable {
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
				fmt.Fprintf(&b, "            result.%s = optional(json, %s, %s);\n", name, key, javaDecoder(&typeRef{kind: f.ref.kind, elem: f.ref.elem, name: f.ref.name}, 0))
			case f.ref.kind == kList || f.ref.kind == kMap:
				fmt.Fprintf(&b, "            result.%s = %s;\n", name, javaDecode(f.ref, "json.opt("+key+")", 0))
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
			fmt.Fprintf(&b, "            if (%s != null) json.put(%s, %s);\n", name, key, javaEncode(f.ref, name, 0))
		}
		b.WriteString("            return json;\n        }\n    }\n")
	}
	b.WriteString(javaHelpers)
	b.WriteString("}\n")
	return b.Bytes()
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
