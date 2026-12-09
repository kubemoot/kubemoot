package main

import (
	"fmt"

	kafka "github.com/segmentio/kafka-go"
)

func main() { fmt.Println(kafka.LastOffset) }
