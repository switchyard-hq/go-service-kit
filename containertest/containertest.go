// Package containertest starts the real dependencies of integration and e2e
// tests in containers (Testcontainers). Import it from tests only.
package containertest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"

	dockercontainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// kafkaImage is the GraalVM native build of Apache Kafka: same broker and
	// settings, ready in about 1s with ~180 MiB (the JVM image takes ~7s and
	// ~300 MiB, measured 2026-12-22). Keep it in step with the switchyard
	// repo's deploy/compose.yaml.
	kafkaImage = "apache/kafka-native:4.4.0"
	// kafkaStartTimeout bounds how long the broker may take to come up.
	kafkaStartTimeout = 2 * time.Minute
)

var errNotTCP = errors.New("listener address is not TCP")

// Server is a dependency running in a container.
type Server struct {
	// Addr is the address clients dial, such as "localhost:51234".
	Addr      string
	container testcontainers.Container
}

// Start starts the container request describes for a port, and publishes that
// port under the same number on localhost; port 0 picks a free one. Servers
// that advertise their own address need the same number on both sides.
func Start(
	ctx context.Context, port int, request func(port string) testcontainers.ContainerRequest,
) (*Server, error) {
	if port == 0 {
		var err error
		if port, err = freePort(ctx); err != nil {
			return nil, err
		}
	}
	portText := strconv.Itoa(port)
	described := request(portText)
	described.ExposedPorts = []string{portText + "/tcp"}
	described.HostConfigModifier = bindSamePort(portText)
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: described, Started: true,
	})
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", described.Image, err)
	}
	return &Server{Addr: "localhost:" + portText, container: container}, nil
}

// StartKafka starts a single-node KRaft broker on localhost:port; port 0
// picks a free one.
func StartKafka(ctx context.Context, port int) (*Server, error) {
	return Start(ctx, port, func(port string) testcontainers.ContainerRequest {
		return testcontainers.ContainerRequest{
			Image: kafkaImage,
			Env: map[string]string{
				"KAFKA_NODE_ID":                          "1",
				"KAFKA_PROCESS_ROLES":                    "broker,controller",
				"KAFKA_LISTENERS":                        "PLAINTEXT://:" + port + ",CONTROLLER://:9093",
				"KAFKA_ADVERTISED_LISTENERS":             "PLAINTEXT://localhost:" + port,
				"KAFKA_CONTROLLER_LISTENER_NAMES":        "CONTROLLER",
				"KAFKA_LISTENER_SECURITY_PROTOCOL_MAP":   "CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT",
				"KAFKA_CONTROLLER_QUORUM_VOTERS":         "1@localhost:9093",
				"KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR": "1",
				"KAFKA_TRANSACTION_STATE_LOG_MIN_ISR":    "1",
				"KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS": "0",
				"KAFKA_AUTO_CREATE_TOPICS_ENABLE":        "false",
			},
			WaitingFor: wait.ForLog("Kafka Server started").WithStartupTimeout(kafkaStartTimeout),
		}
	})
}

// Stop removes the container.
func (s *Server) Stop(ctx context.Context) error {
	if err := s.container.Terminate(ctx); err != nil {
		return fmt.Errorf("stop container: %w", err)
	}
	return nil
}

// bindSamePort publishes the container's port on the same localhost port.
func bindSamePort(port string) func(*dockercontainer.HostConfig) {
	containerPort := network.MustParsePort(port + "/tcp")
	return func(config *dockercontainer.HostConfig) {
		config.PortBindings = network.PortMap{containerPort: {{
			HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: port,
		}}}
	}
}

// freePort asks the OS for a port nobody is using.
func freePort(ctx context.Context) (int, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("find a free port: %w", err)
	}
	defer func() { _ = listener.Close() }()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("find a free port: %w: %v", errNotTCP, listener.Addr())
	}
	return addr.Port, nil
}
