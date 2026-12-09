package main

import (
	"testing"

	kafka "github.com/segmentio/kafka-go"
)

func TestKafkaIsNotUsed(t *testing.T) { _ = kafka.LastOffset }
