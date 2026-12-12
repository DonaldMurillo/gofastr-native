package org.json;

import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;

public class JSONObject {
    private final Map<String, Object> values = new LinkedHashMap<>();

    public JSONObject put(String key, Object value) { values.put(key, value); return this; }
    public Object opt(String key) { return values.get(key); }
    public boolean has(String key) { return values.containsKey(key); }
    public boolean isNull(String key) { return opt(key) == null; }
    public Iterator<String> keys() { return values.keySet().iterator(); }
}
