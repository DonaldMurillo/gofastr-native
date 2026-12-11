package android.net.nsd;

import java.nio.charset.StandardCharsets;
import java.util.LinkedHashMap;
import java.util.Map;

public class NsdServiceInfo {
    private String type;
    private String name;
    private int port;
    private final Map<String, byte[]> attributes = new LinkedHashMap<>();

    public String getServiceType() { return type; }
    public void setServiceType(String value) { type = value; }
    public String getServiceName() { return name; }
    public void setServiceName(String value) { name = value; }
    public int getPort() { return port; }
    public void setPort(int value) { port = value; }
    public Map<String, byte[]> getAttributes() { return attributes; }
    public void setAttribute(String key, String value) { attributes.put(key, value.getBytes(StandardCharsets.UTF_8)); }
}
