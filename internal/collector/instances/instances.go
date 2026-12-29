package instances

import (
	"context"
	"log/slog"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
)

const Name = "instances"

// Collector emits capacity, CPU, memory, and info for each AAP node.
type Collector struct {
	client client.Client
	logger *slog.Logger

	capacity         *prometheus.Desc
	consumedCapacity *prometheus.Desc
	cpuCores         *prometheus.Desc
	memoryBytes      *prometheus.Desc
	info             *prometheus.Desc
}

// New returns a Collector with defaults. Use NewWithFlags for CLI integration.
func New() *Collector { return &Collector{} }

// NewWithFlags registers no flags (instances has no filter options) but keeps the pattern consistent.
func NewWithFlags(_ *kingpin.Application) *Collector { return New() }

func (c *Collector) GetName() string { return Name }

func (c *Collector) Build(logger *slog.Logger, cl client.Client) error {
	c.logger = logger.With("collector", Name)
	c.client = cl

	c.capacity = prometheus.NewDesc("aap_instance_capacity", "Capacity of the AAP node.",
		[]string{"hostname", "node_type"}, nil)
	c.consumedCapacity = prometheus.NewDesc("aap_instance_consumed_capacity", "Consumed capacity of the AAP node.",
		[]string{"hostname", "node_type"}, nil)
	c.cpuCores = prometheus.NewDesc("aap_instance_cpu_cores", "CPU cores on the AAP node.",
		[]string{"hostname"}, nil)
	c.memoryBytes = prometheus.NewDesc("aap_instance_memory_bytes", "Memory bytes on the AAP node.",
		[]string{"hostname"}, nil)
	c.info = prometheus.NewDesc("aap_instance_info", "AAP node info (always 1).",
		[]string{"hostname", "node_type", "version", "enabled"}, nil)
	return nil
}

func (c *Collector) Collect(ctx context.Context, ch chan<- prometheus.Metric) error {
	insts, err := c.client.GetInstances(ctx)
	if err != nil {
		return err
	}
	for _, inst := range insts {
		enabled := "false"
		if inst.Enabled {
			enabled = "true"
		}
		ch <- prometheus.MustNewConstMetric(c.capacity, prometheus.GaugeValue, inst.Capacity, inst.Hostname, inst.NodeType)
		ch <- prometheus.MustNewConstMetric(c.consumedCapacity, prometheus.GaugeValue, inst.ConsumedCapacity, inst.Hostname, inst.NodeType)
		ch <- prometheus.MustNewConstMetric(c.cpuCores, prometheus.GaugeValue, float64(inst.CPU), inst.Hostname)
		ch <- prometheus.MustNewConstMetric(c.memoryBytes, prometheus.GaugeValue, float64(inst.Memory), inst.Hostname)
		ch <- prometheus.MustNewConstMetric(c.info, prometheus.GaugeValue, 1.0, inst.Hostname, inst.NodeType, inst.Version, enabled)
	}
	return nil
}

func (c *Collector) Close() error { return nil }
