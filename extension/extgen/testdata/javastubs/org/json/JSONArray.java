package org.json;

import java.util.ArrayList;
import java.util.List;

/** Test stub with the org.json API the generated code uses. */
public class JSONArray {
    final List<Object> values = new ArrayList<>();

    public int length() {
        return values.size();
    }

    public Object get(int index) throws JSONException {
        return values.get(index);
    }

    public JSONArray put(Object value) {
        values.add(value == null ? JSONObject.NULL : value);
        return this;
    }

    @Override
    public String toString() {
        StringBuilder out = new StringBuilder("[");
        for (Object value : values) {
            if (out.length() > 1) out.append(',');
            out.append(JSONObject.write(value));
        }
        return out.append(']').toString();
    }
}
