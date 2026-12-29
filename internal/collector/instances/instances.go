// Package instances collects capacity, CPU, memory and info of the AAP nodes.
package instances

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

// API is the part of the AAP client this collector uses.
type API interface {
	GetInstances(ctx context.Context) ([]client.Instance, error)
}

var (
	capacity         = snapshot.Desc{Name: "aap.instance.capacity", Unit: "{fork}", Description: "Capacity of the node."}
	consumedCapacity = snapshot.Desc{Name: "aap.instance.consumed_capacity", Unit: "{fork}", Description: "Consumed capacity of the node."}
	cpuCores         = snapshot.Desc{Name: "aap.instance.cpu.cores", Unit: "{core}", Description: "CPU cores of the node."}
	memory           = snapshot.Desc{Name: "aap.instance.memory", Unit: "By", Description: "Memory of the node."}
	info             = snapshot.Desc{Name: "aap.instance.info", Description: "Node information (always 1)."}
)

// Collector implements runner.Collector.
type Collector struct{ api API }

// New returns the instances collector.
func New(api API) *Collector { return &Collector{api} }

// Name implements runner.Collector.
func (*Collector) Name() string { return "instances" }

// Collect implements runner.Collector.
func (c *Collector) Collect(ctx context.Context, s *snapshot.Snapshot) error {
	insts, err := c.api.GetInstances(ctx)
	if err != nil {
		return err
	}
	for _, inst := range insts {
		host := attribute.String("hostname", inst.Hostname)
		kind := attribute.String("node_type", inst.NodeType)
		s.Set(capacity, inst.Capacity, host, kind)
		s.Set(consumedCapacity, inst.ConsumedCapacity, host, kind)
		s.Set(cpuCores, float64(inst.CPU), host)
		s.Set(memory, float64(inst.Memory), host)
		s.Set(info, 1, host, kind, attribute.String("version", inst.Version), attribute.Bool("enabled", inst.Enabled))
	}
	return nil
}
