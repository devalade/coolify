package backup

import "strconv"

// CompressionPercentages are the CPU shares of the host that a backup may use
// for compression.
var CompressionPercentages = []int{25, 50, 75, 100}

// CPUPercentage reads the configured compression percentage. Any value the
// backup compression does not support falls back to 25.
func CPUPercentage(configured int) int {
	for _, percentage := range CompressionPercentages {
		if configured == percentage {
			return configured
		}
	}

	return 25
}

// CompressorCommand returns the shell snippet that prints the compressor for a
// backup pipe. It uses pigz with the configured share of the CPUs of the host
// when pigz is installed, and gzip otherwise.
func CompressorCommand(cpuPercentage int) string {
	cpuPercentage = CPUPercentage(cpuPercentage)

	return "if command -v pigz >/dev/null 2>&1; then printf 'pigz -3 -p %s' \"$(( ($(nproc) * " +
		strconv.Itoa(cpuPercentage) + " + 99) / 100 ))\"; else printf 'gzip -3'; fi"
}
