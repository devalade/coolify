package proxy

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// E14CheckInput is the server state that CheckProxy reads. The caller supplies the values
// that need a remote call: the container status, the host addresses of the proxy ports and
// whether another process listens on them.
type E14CheckInput struct {
	Functional  bool
	BuildServer bool
	ProxyType   string
	ForceStop   bool
	FromUI      bool
	Swarm       bool
	Cloudflare  bool
	// Status is getContainerStatus() of the proxy container.
	Status string
	// Configuration is the proxy compose file, used to find the published ports.
	Configuration string
	// HostAddressesByPort maps a published port to its host addresses. A nil value means
	// the proxy binds every address, so any listener blocks it.
	HostAddressesByPort map[int]*[]string
	// PublishesOnlyUncheckedPorts is true when every port is a variable that only Compose
	// resolves on start.
	PublishesOnlyUncheckedPorts bool
	// PortConflicts is the result of the port checks, by port.
	PortConflicts map[int]bool
}

// E14ShouldStartProxy is the decision of CheckProxy: start the proxy or not. The errors are
// the messages the UI shows.
func E14ShouldStartProxy(input E14CheckInput) (bool, error) {
	if !input.Functional {
		return false, nil
	}
	if input.BuildServer {
		return false, nil
	}
	if (input.ProxyType == "" || input.ProxyType == "NONE" || input.ForceStop) && !input.FromUI {
		return false, nil
	}
	if input.ProxyType == "NONE" || input.BuildServer {
		if input.FromUI {
			return false, errors.New("Proxy should not run. You selected the Custom Proxy.")
		}

		return false, nil
	}

	if input.Swarm {
		if input.Status == "running" {
			return false, nil
		}

		return true, nil
	}

	if input.Status == "running" {
		return false, nil
	}
	if input.Cloudflare {
		return false, nil
	}

	ports := make([]int, 0, len(input.HostAddressesByPort))
	for port := range input.HostAddressesByPort {
		ports = append(ports, port)
	}
	sort.Ints(ports)
	if len(ports) == 0 {
		// Variable ports such as ${HTTP_PORT}:80 are only resolved by Compose on start.
		return input.PublishesOnlyUncheckedPorts, nil
	}
	for _, port := range ports {
		if !input.PortConflicts[port] {
			continue
		}
		if input.FromUI {
			return false, fmt.Errorf("Port %d is in use.<br>You must stop the process using this port.<br><br>Docs: <a target='_blank' class='dark:text-white hover:underline' href='https://coolify.io/docs'>https://coolify.io/docs</a><br>Discord: <a target='_blank' class='dark:text-white hover:underline' href='https://coolify.io/discord'>https://coolify.io/discord</a>", port)
		}

		return false, nil
	}

	return true, nil
}

// E14BlockingListenerPattern is the extended regular expression that matches only the
// listeners that block the bind of a port. A nil hostAddresses means the proxy binds all
// addresses, so every listener blocks it and the pattern is empty.
func E14BlockingListenerPattern(port int, hostAddresses *[]string) string {
	if hostAddresses == nil {
		return ""
	}

	addresses := []string{`0\.0\.0\.0`, `\*`, `\[::\]`, `::`}
	for _, hostAddress := range *hostAddresses {
		escaped := strings.ReplaceAll(hostAddress, ".", `\.`)
		addresses = append(addresses, escaped, `\[`+escaped+`\]`)
	}

	return `(^|[[:space:]])(` + strings.Join(addresses, "|") + `)(%[^[:space:]]+)?:` + fmt.Sprint(port) + `([[:space:]]|$)`
}

// E14PortCheckScript is the shell script that decides whether another process listens on
// the port. It exits 0 and prints port_free or port_conflict|<details>.
func E14PortCheckScript(port int, containerName string, hostAddresses *[]string) string {
	blockingListenerPattern := E14BlockingListenerPattern(port, hostAddresses)
	blockingListenerFilter := ""
	if blockingListenerPattern != "" {
		blockingListenerFilter = " | grep -E " + ShellQuote(blockingListenerPattern)
	}

	dockerPortPattern := ShellQuote(`"` + fmt.Sprint(port) + `/tcp"`)
	socketPort := ShellQuote(":" + fmt.Sprint(port))
	portSuffixPattern := ShellQuote(":" + fmt.Sprint(port) + " ")
	listenerInProcNet := E14ListenerInProcNetCommand(port)

	getProxyContainerID := "docker ps -a --filter name=" + containerName + " --format '{{.ID}}'"
	checkProxyPortScript := `
            CONTAINER_ID=$(` + getProxyContainerID + `);
            if [ ! -z "$CONTAINER_ID" ]; then
                if docker inspect $CONTAINER_ID --format '{{json .NetworkSettings.Ports}}' | grep -q ` + dockerPortPattern + `; then
                    echo 'proxy_using_port';
                    exit 0;
                fi;
            fi;
        `

	return `
            ` + checkProxyPortScript + `
            
            # Try ss command first
            if command -v ss >/dev/null 2>&1; then
                ss_output=$(ss -Htuln state listening sport = ` + socketPort + ` 2>/dev/null` + blockingListenerFilter + `);
                if [ -z "$ss_output" ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                count=$(echo "$ss_output" | grep -c ` + portSuffixPattern + `);
                if [ $count -eq 0 ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                echo "port_conflict|$ss_output";
                exit 0;
            fi;
            
            # Try netstat as fallback
            if command -v netstat >/dev/null 2>&1; then
                netstat_output=$(netstat -tuln 2>/dev/null | grep ` + portSuffixPattern + blockingListenerFilter + `);
                if [ -z "$netstat_output" ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                count=$(echo "$netstat_output" | grep -c 'LISTEN');
                if [ $count -eq 0 ]; then
                    echo 'port_free';
                    exit 0;
                fi;
                echo "port_conflict|$netstat_output";
                exit 0;
            fi;
            
            # Final fallback without tools: the kernel socket table
            if ` + listenerInProcNet + `; then
                echo 'port_conflict|proc_net_tcp';
            else
                echo 'port_free';
            fi;
        `
}

// E14ParsePortCheckOutput reports a conflict when the check script ran and found a
// listener.
func E14ParsePortCheckOutput(exitCode int, output string) bool {
	return exitCode == 0 && strings.HasPrefix(strings.TrimSpace(output), "port_conflict|")
}

// E14ListenerInProcNetCommand is the shell condition that is true when a TCP socket listens
// on the port on any address, read from the kernel socket table.
func E14ListenerInProcNetCommand(port int) string {
	listenPattern := ShellQuote(fmt.Sprintf(`^ *[0-9]+: [0-9A-F]+:%04X [0-9A-F]+:[0-9A-F]+ 0A `, port))

	return "cat /proc/net/tcp /proc/net/tcp6 2>/dev/null | grep -qE " + listenPattern
}
