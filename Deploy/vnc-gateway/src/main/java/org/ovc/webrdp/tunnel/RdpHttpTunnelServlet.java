package org.ovc.webrdp.tunnel;

import javax.servlet.http.HttpServletRequest;
import org.apache.guacamole.GuacamoleException;
import org.apache.guacamole.net.GuacamoleSocket;
import org.apache.guacamole.net.GuacamoleTunnel;
import org.apache.guacamole.net.InetGuacamoleSocket;
import org.apache.guacamole.net.SimpleGuacamoleTunnel;
import org.apache.guacamole.protocol.ConfiguredGuacamoleSocket;
import org.apache.guacamole.protocol.GuacamoleConfiguration;
import org.apache.guacamole.servlet.GuacamoleHTTPTunnelServlet;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * HTTP-based tunnel servlet for RDP connections.
 * Redeems a single-use OpenQZ console ticket and connects through its relay.
 */
public class RdpHttpTunnelServlet extends GuacamoleHTTPTunnelServlet {

    private static final Logger logger = LoggerFactory.getLogger(RdpHttpTunnelServlet.class);

    @Override
    protected GuacamoleTunnel doConnect(HttpServletRequest request) throws GuacamoleException {

        final ConsoleSession session;
        try {
            session = ConsoleSessionRedeemer.redeem(request.getParameter("ticket"));
        } catch (Exception e) {
            logger.warn("OpenQZ console ticket redeem failed: {}", e.getMessage());
            throw new GuacamoleException("Console session could not be opened", e);
        }
        GuacamoleConfiguration config = RdpConnectionConfig.build(
                session.getHostname(), "2179", "", "", "", "vmconnect",
                session.getVmGuid(), request.getParameter("width"), request.getParameter("height"));

        // Connect to guacd
        try {
            InetGuacamoleSocket guacdSocket = new InetGuacamoleSocket(
                    GuacdConfig.getHostname(), GuacdConfig.getPort());
            GuacamoleSocket socket = new ConfiguredGuacamoleSocket(guacdSocket, config);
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
}
