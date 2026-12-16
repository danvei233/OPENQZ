package org.ovc.webrdp.tunnel;

final class ConsoleSession {

    private final String hostname;
    private final String vmGuid;

    ConsoleSession(String hostname, String vmGuid) {
        this.hostname = hostname;
        this.vmGuid = vmGuid;
    }

    String getHostname() {
        return hostname;
    }

    String getVmGuid() {
        return vmGuid;
    }
}
