package org.ovc.webrdp.tunnel;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.regex.Pattern;

final class ConsoleSessionRedeemer {

    private static final Pattern TICKET = Pattern.compile("[0-9a-f]{64}");
    private static final ObjectMapper JSON = new ObjectMapper();

    private ConsoleSessionRedeemer() {
    }

    static ConsoleSession redeem(String ticket) throws Exception {
        if (ticket == null || !TICKET.matcher(ticket).matches()) {
            throw new IllegalArgumentException("A valid console ticket is required");
        }
        String api = requiredEnvironment("OPENQZ_API_URL").replaceAll("/+$", "");
        String secret = requiredEnvironment("OPENQZ_VNC_GATEWAY_SECRET");
        URL endpoint = new URL(api + "/api/v1/internal/vnc/sessions/" + ticket + "/redeem");
        HttpURLConnection connection = (HttpURLConnection) endpoint.openConnection();
        connection.setRequestMethod("POST");
        connection.setConnectTimeout(5000);
        connection.setReadTimeout(10000);
        connection.setDoOutput(true);
        connection.setRequestProperty("Authorization", "Bearer " + secret);
        connection.setRequestProperty("Content-Type", "application/json");
        connection.setFixedLengthStreamingMode(2);
        try (OutputStream output = connection.getOutputStream()) {
            output.write("{}".getBytes(StandardCharsets.UTF_8));
        }
        int status = connection.getResponseCode();
        InputStream stream = status >= 200 && status < 300
                ? connection.getInputStream() : connection.getErrorStream();
        if (stream == null) {
            throw new IllegalStateException("Console session redeem failed with HTTP " + status);
        }
        JsonNode result;
        try (InputStream body = stream) {
            result = JSON.readTree(body);
        } finally {
            connection.disconnect();
        }
        if (status < 200 || status >= 300) {
            throw new IllegalStateException("Console session redeem failed with HTTP " + status);
        }
        String hostname = text(result, "hostname");
        JsonNode portValue = result == null ? null : result.get("port");
        String port = portValue != null && portValue.isNumber() ? portValue.asText() : text(result, "port");
        String vmGuid = text(result, "vmGuid");
        if (hostname.isEmpty() || !port.equals("2179") || vmGuid.isEmpty()) {
            throw new IllegalStateException("Console session response is incomplete");
        }
        return new ConsoleSession(hostname, vmGuid);
    }

    private static String requiredEnvironment(String name) {
        String value = System.getenv(name);
        if (value == null || value.trim().isEmpty()) {
            throw new IllegalStateException(name + " is not configured");
        }
        return value.trim();
    }

    private static String text(JsonNode object, String field) {
        JsonNode value = object == null ? null : object.get(field);
        return value != null && value.isTextual() ? value.asText() : "";
    }
}
