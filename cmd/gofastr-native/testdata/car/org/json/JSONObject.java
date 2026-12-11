package org.json;

import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;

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
}
