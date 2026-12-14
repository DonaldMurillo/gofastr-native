package org.json;

import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/** Test stub with the org.json API the generated code uses, plus a small parser. */
public class JSONObject {
    public static final Object NULL = new Object() {
        @Override
        public String toString() {
            return "null";
        }
    };

    final Map<String, Object> values = new TreeMap<>();

    public JSONObject() {}

    public JSONObject(String text) throws JSONException {
        Parser parser = new Parser(text);
        Object value = parser.value();
        parser.end();
        if (!(value instanceof JSONObject)) throw new JSONException("expected an object");
        values.putAll(((JSONObject) value).values);
    }

    public Object opt(String key) {
        return values.get(key);
    }

    public Object get(String key) throws JSONException {
        Object value = values.get(key);
        if (value == null) throw new JSONException("no value for " + key);
        return value;
    }

    public Iterator<String> keys() {
        return new ArrayList<>(values.keySet()).iterator();
    }

    public JSONObject put(String key, boolean value) throws JSONException {
        return put(key, (Object) value);
    }

    public JSONObject put(String key, int value) throws JSONException {
        return put(key, (Object) value);
    }

    public JSONObject put(String key, long value) throws JSONException {
        return put(key, (Object) value);
    }

    public JSONObject put(String key, double value) throws JSONException {
        return put(key, (Object) value);
    }

    public JSONObject put(String key, Object value) throws JSONException {
        if (value == null) {
            values.remove(key);
        } else {
            values.put(key, value);
        }
        return this;
    }

    @Override
    public String toString() {
        StringBuilder out = new StringBuilder("{");
        for (Map.Entry<String, Object> entry : values.entrySet()) {
            if (out.length() > 1) out.append(',');
            out.append(quote(entry.getKey())).append(':').append(write(entry.getValue()));
        }
        return out.append('}').toString();
    }

    static String write(Object value) {
        if (value instanceof String) return quote((String) value);
        return String.valueOf(value);
    }

    static String quote(String text) {
        StringBuilder out = new StringBuilder("\"");
        for (char c : text.toCharArray()) {
            if (c == '"' || c == '\\') out.append('\\');
            out.append(c);
        }
        return out.append('"').toString();
    }

    static final class Parser {
        private final String text;
        private int index;

        Parser(String text) {
            this.text = text;
        }

        void end() throws JSONException {
            space();
            if (index != text.length()) throw new JSONException("trailing content");
        }

        private void space() {
            while (index < text.length() && Character.isWhitespace(text.charAt(index))) index++;
        }

        private boolean take(char c) {
            space();
            if (index < text.length() && text.charAt(index) == c) {
                index++;
                return true;
            }
            return false;
        }

        Object value() throws JSONException {
            space();
            if (take('{')) {
                JSONObject object = new JSONObject();
                if (take('}')) return object;
                do {
                    space();
                    String key = string();
                    if (!take(':')) throw new JSONException("expected :");
                    object.values.put(key, value());
                } while (take(','));
                if (!take('}')) throw new JSONException("expected }");
                return object;
            }
            if (take('[')) {
                JSONArray array = new JSONArray();
                if (take(']')) return array;
                do {
                    array.values.add(value());
                } while (take(','));
                if (!take(']')) throw new JSONException("expected ]");
                return array;
            }
            if (text.charAt(index) == '"') return string();
            for (String word : new String[] {"true", "false", "null"}) {
                if (text.startsWith(word, index)) {
                    index += word.length();
                    return word.equals("null") ? NULL : Boolean.valueOf(word);
                }
            }
            int start = index;
            while (index < text.length() && "+-0123456789.eE".indexOf(text.charAt(index)) >= 0) index++;
            String number = text.substring(start, index);
            if (number.isEmpty()) throw new JSONException("unexpected input at " + start);
            if (number.contains(".") || number.contains("e") || number.contains("E")) return Double.valueOf(number);
            return Long.valueOf(number);
        }

        private String string() throws JSONException {
            if (!take('"')) throw new JSONException("expected a string");
            StringBuilder out = new StringBuilder();
            while (index < text.length() && text.charAt(index) != '"') {
                char c = text.charAt(index++);
                if (c == '\\') c = text.charAt(index++);
                out.append(c);
            }
            index++;
            return out.toString();
        }
    }
}
