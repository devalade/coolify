package sentinel

import "sort"

// PressureFor is App\Support\Metrics\PressureLevel::for: a percentage above the
// error threshold is an error, above the warning threshold a warning, and
// anything else, including a missing value, ok.
func PressureFor(percent *float64, kind string) string {
	if percent == nil {
		return "ok"
	}

	warn, fail := 70.0, 90.0
	if kind == "disk" {
		warn, fail = 80.0, 90.0
	}

	switch {
	case *percent >= fail:
		return "error"
	case *percent >= warn:
		return "warning"
	}

	return "ok"
}

// PressureTextClass is the text color class of a pressure level.
func PressureTextClass(level string) string {
	switch level {
	case "error":
		return "text-red-500 dark:text-red-400"
	case "warning":
		return "text-orange-500 dark:text-warning"
	}

	return "text-black dark:text-fg"
}

// PressureBarClass is the bar color class of a pressure level.
func PressureBarClass(level string) string {
	switch level {
	case "error":
		return "bg-red-500 dark:bg-red-400"
	case "warning":
		return "bg-orange-500 dark:bg-warning"
	}

	return "bg-neutral-400 dark:bg-white/30"
}

// FleetRow is one server as the Fleet page hands it to the aggregator.
type FleetRow struct {
	Name        string   `json:"name"`
	Online      bool     `json:"online"`
	Reporting   bool     `json:"reporting"`
	CPU         *float64 `json:"cpu"`
	MemUsed     *int64   `json:"memUsed"`
	MemTotal    *int64   `json:"memTotal"`
	DiskUsed    *int64   `json:"diskUsed"`
	DiskTotal   *int64   `json:"diskTotal"`
	DiskPercent *float64 `json:"diskPercent"`
	NetRx       *float64 `json:"netRx"`
	NetTx       *float64 `json:"netTx"`
	Load1       *float64 `json:"load1"`
	Containers  int64    `json:"containers"`
}

// BusiestServer is the server with the highest value of one metric.
type BusiestServer struct {
	Name    string  `json:"name"`
	Percent float64 `json:"percent"`
}

// FleetKPI is the Fleet page's headline aggregate of every server.
type FleetKPI struct {
	ServersOnline    int            `json:"serversOnline"`
	ServersReporting int            `json:"serversReporting"`
	ServersTotal     int            `json:"serversTotal"`
	NeedsAttention   int            `json:"needsAttention"`
	CPUAvg           float64        `json:"cpuAvg"`
	CPUApproximate   bool           `json:"cpuApproximate"`
	CPUBusiest       *BusiestServer `json:"cpuBusiest"`
	MemUsed          int64          `json:"memUsed"`
	MemTotal         int64          `json:"memTotal"`
	MemPercent       float64        `json:"memPercent"`
	DiskUsed         int64          `json:"diskUsed"`
	DiskTotal        int64          `json:"diskTotal"`
	DiskPercent      float64        `json:"diskPercent"`
	NetRx            float64        `json:"netRx"`
	NetTx            float64        `json:"netTx"`
	LoadBusiest      float64        `json:"loadBusiest"`
	LoadAvg          float64        `json:"loadAvg"`
	Containers       int64          `json:"containers"`
}

// FleetKPIs aggregates the rows of every server into the Fleet headline. Only
// online servers whose Sentinel returned current metrics give values.
func FleetKPIs(rows []FleetRow) FleetKPI {
	online := make([]FleetRow, 0, len(rows))
	for _, row := range rows {
		if row.Online {
			online = append(online, row)
		}
	}
	reporting := make([]FleetRow, 0, len(online))
	for _, row := range online {
		if row.Reporting {
			reporting = append(reporting, row)
		}
	}

	cpuValues := presentValues(reporting, func(row FleetRow) *float64 { return row.CPU })
	cpuAvg := 0.0
	if len(cpuValues) > 0 {
		cpuAvg = roundTo(sumFloats(cpuValues)/float64(len(cpuValues)), 1)
	}

	var busiest *BusiestServer
	for _, row := range reporting {
		if row.CPU == nil {
			continue
		}
		if busiest == nil || *row.CPU > busiest.Percent {
			busiest = &BusiestServer{Name: row.Name, Percent: *row.CPU}
		}
	}

	memUsed := sumInts(reporting, func(row FleetRow) *int64 { return row.MemUsed })
	memTotal := sumInts(reporting, func(row FleetRow) *int64 { return row.MemTotal })
	diskUsed := sumInts(reporting, func(row FleetRow) *int64 { return row.DiskUsed })
	diskTotal := sumInts(reporting, func(row FleetRow) *int64 { return row.DiskTotal })
	load1 := presentValues(reporting, func(row FleetRow) *float64 { return row.Load1 })

	needsAttention := 0
	for _, row := range reporting {
		hot := PressureFor(row.CPU, "cpu") != "ok" ||
			PressureFor(intPercent(row.MemUsed, row.MemTotal), "memory") != "ok" ||
			PressureFor(row.DiskPercent, "disk") != "ok"
		if hot {
			needsAttention++
		}
	}

	loadBusiest := 0.0
	loadAvg := 0.0
	if len(load1) > 0 {
		loadBusiest = load1[0]
		for _, value := range load1[1:] {
			if value > loadBusiest {
				loadBusiest = value
			}
		}
		loadAvg = roundTo(sumFloats(load1)/float64(len(load1)), 2)
	}

	netRx := sumFloats(presentValues(reporting, func(row FleetRow) *float64 { return row.NetRx }))
	netTx := sumFloats(presentValues(reporting, func(row FleetRow) *float64 { return row.NetTx }))

	containers := int64(0)
	for _, row := range reporting {
		containers += row.Containers
	}

	return FleetKPI{
		ServersOnline:    len(online),
		ServersReporting: len(reporting),
		ServersTotal:     len(rows),
		NeedsAttention:   needsAttention,
		CPUAvg:           cpuAvg,
		CPUApproximate:   len(cpuValues) > 1,
		CPUBusiest:       busiest,
		MemUsed:          memUsed,
		MemTotal:         memTotal,
		MemPercent:       ratioPercent(memUsed, memTotal),
		DiskUsed:         diskUsed,
		DiskTotal:        diskTotal,
		DiskPercent:      ratioPercent(diskUsed, diskTotal),
		NetRx:            netRx,
		NetTx:            netTx,
		LoadBusiest:      loadBusiest,
		LoadAvg:          loadAvg,
		Containers:       containers,
	}
}

// SumSeriesByBucket sums series of several servers bucket by bucket. An "avg"
// mode averages the values present in a bucket instead.
func SumSeriesByBucket(seriesPerServer [][]SeriesPoint, mode string) []SeriesPoint {
	totals := map[int64]float64{}
	counts := map[int64]int64{}
	for _, series := range seriesPerServer {
		for _, point := range series {
			totals[point.Time] += point.Value
			counts[point.Time]++
		}
	}

	buckets := make([]int64, 0, len(totals))
	for bucket := range totals {
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })

	out := make([]SeriesPoint, 0, len(buckets))
	for _, bucket := range buckets {
		value := totals[bucket]
		if mode == "avg" {
			value /= float64(counts[bucket])
		}
		out = append(out, SeriesPoint{Time: bucket, Value: roundTo(value, 2)})
	}

	return out
}

// RankContainers ranks containers by one load metric, largest first.
func RankContainers(containers []ContainerUsage, metric string, limit int) []ContainerUsage {
	key := func(container ContainerUsage) float64 {
		value := container.CPU
		switch metric {
		case "memory":
			value = nil
			if container.MemUsed != nil {
				converted := float64(*container.MemUsed)
				value = &converted
			}
		case "disk":
			value = nil
			if container.DiskBytes != nil {
				converted := float64(*container.DiskBytes)
				value = &converted
			}
		case "network":
			value = container.Net
		}
		if value == nil {
			return 0
		}

		return *value
	}

	ranked := append([]ContainerUsage(nil), containers...)
	sort.SliceStable(ranked, func(i, j int) bool { return key(ranked[i]) > key(ranked[j]) })
	if limit < len(ranked) {
		ranked = ranked[:limit]
	}

	return ranked
}

func presentValues(rows []FleetRow, value func(FleetRow) *float64) []float64 {
	values := make([]float64, 0, len(rows))
	for _, row := range rows {
		if item := value(row); item != nil {
			values = append(values, *item)
		}
	}

	return values
}

func sumFloats(values []float64) float64 {
	total := 0.0
	for _, value := range values {
		total += value
	}

	return total
}

func sumInts(rows []FleetRow, value func(FleetRow) *int64) int64 {
	var total int64
	for _, row := range rows {
		if item := value(row); item != nil {
			total += *item
		}
	}

	return total
}

// intPercent is the PHP percent() of two integer values.
func intPercent(used, total *int64) *float64 {
	if total == nil || *total == 0 {
		value := 0.0
		return &value
	}
	value := 0.0
	if used != nil {
		value = roundTo(float64(*used)/float64(*total)*100, 1)
	}

	return &value
}

// ratioPercent is round((used / total) * 100, 1), with a missing or zero total
// reading as 0.
func ratioPercent(used, total int64) float64 {
	if total == 0 {
		return 0
	}

	return roundTo(float64(used)/float64(total)*100, 1)
}
