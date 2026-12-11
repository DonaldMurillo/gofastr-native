package org.json;

import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.StringJoiner;

/** In-memory JSON objects for exercising the adapter on the JVM. */
public class JSONObject {
    private final Map<String, Object> values = new LinkedHashMap<>();

    public JSONObject put(String key, Object value) {
        values.put(key, value);
        return this;
    }

    public boolean has(String key) {
        return values.containsKey(key);
    }

    public boolean isNull(String key) {
        return values.get(key) == null;
    }

    public Object get(String key) throws JSONException {
        if (!has(key)) {
            throw new JSONException("Missing key " + key);
        }
        return values.get(key);
    }

    public Iterator<String> keys() {
        return values.keySet().iterator();
    }

    @Override
    public String toString() {
        StringJoiner json = new StringJoiner(",", "{", "}");
        for (Map.Entry<String, Object> entry : values.entrySet()) {
            Object value = entry.getValue();
            json.add(quote(entry.getKey()) + ":" + (value instanceof String ? quote((String) value) : value));
        }
        return json.toString();
    }

    private static String quote(String value) {
        StringBuilder json = new StringBuilder("\"");
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (c < ' ') {
                json.append(String.format("\\u%04x", (int) c));
            } else {
                if (c == '\\' || c == '"') {
                    json.append('\\');
                }
                json.append(c);
            }
        }
        return json.append('"').toString();
    }
}
