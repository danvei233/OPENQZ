package org.ovc.webrdp.tunnel;

import java.util.List;
import java.util.Map;
import javax.websocket.EndpointConfig;
import javax.websocket.Session;
import javax.websocket.server.ServerEndpoint;
import org.apache.guacamole.GuacamoleException;
import org.apache.guacamole.net.GuacamoleSocket;
import org.apache.guacamole.net.GuacamoleTunnel;
import org.apache.guacamole.net.InetGuacamoleSocket;
import org.apache.guacamole.net.SimpleGuacamoleTunnel;
import org.apache.guacamole.protocol.ConfiguredGuacamoleSocket;
import org.apache.guacamole.protocol.GuacamoleConfiguration;
import org.apache.guacamole.websocket.GuacamoleWebSocketTunnelEndpoint;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * WebSocket-based tunnel endpoint for RDP connections.
 * A single-use OpenQZ console ticket is passed via the WebSocket URL.
 */
@ServerEndpoint(value = "/websocket-tunnel", subprotocols = {"guacamole"})
public class RdpWebSocketTunnelEndpoint extends GuacamoleWebSocketTunnelEndpoint {

    private static final Logger logger = LoggerFactory.getLogger(RdpWebSocketTunnelEndpoint.class);

    @Override
    protected GuacamoleTunnel createTunnel(Session session, EndpointConfig config)
            throws GuacamoleException {

        // Get query parameters from the WebSocket session
        Map<String, List<String>> params = session.getRequestParameterMap();
        final ConsoleSession console;
        try {
            console = ConsoleSessionRedeemer.redeem(getParam(params, "ticket"));
        } catch (Exception e) {
            logger.warn("OpenQZ console ticket redeem failed: {}", e.getMessage());
            throw new GuacamoleException("Console session could not be opened", e);
        }
        GuacamoleConfiguration rdpConfig = RdpConnectionConfig.build(
                console.getHostname(), "2179", "", "", "", "vmconnect",
                console.getVmGuid(), getParam(params, "width"), getParam(params, "height"));

        // Connect to guacd
        try {
            InetGuacamoleSocket guacdSocket = new InetGuacamoleSocket(
                    GuacdConfig.getHostname(), GuacdConfig.getPort());
            GuacamoleSocket socket = new ConfiguredGuacamoleSocket(guacdSocket, rdpConfig);
            GuacamoleTunnel tunnel = new SimpleGuacamoleTunnel(socket);
            return tunnel;

        } catch (GuacamoleException e) {
            logger.error("Failed to open OpenQZ console tunnel: {}", e.getMessage(), e);
            throw e;
        } catch (Exception e) {
            logger.error("Unexpected error opening OpenQZ console tunnel: {}", e.getMessage(), e);
            throw new GuacamoleException("Console connection failed", e);
        }
    }

    /**
     * Helper to extract a single parameter value from the WebSocket parameter map.
     */
    private String getParam(Map<String, List<String>> params, String name) {
        List<String> values = params.get(name);
        if (values != null && !values.isEmpty()) {
            return values.get(0);
        }
        return null;
    }
}
