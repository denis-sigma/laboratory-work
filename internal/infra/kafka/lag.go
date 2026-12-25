package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	segmentkafka "github.com/segmentio/kafka-go"

	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
)

func ObserveGroupLag(ctx context.Context, brokers []string, topic, group string, metrics *telemetry.KafkaMetrics, logger *slog.Logger) {
	client := &segmentkafka.Client{Addr: segmentkafka.TCP(brokers...)}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for ctx.Err() == nil {
		sampleCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		lag, err := groupLag(sampleCtx, client, topic, group)
		cancel()
		if err == nil {
			metrics.Lag(ctx, lag)
		} else if ctx.Err() == nil {
			logger.WarnContext(ctx, "ошибка измерения Kafka lag", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func groupLag(ctx context.Context, client *segmentkafka.Client, topic, group string) (int64, error) {
	metadata, err := client.Metadata(ctx, &segmentkafka.MetadataRequest{Topics: []string{topic}})
	if err != nil {
		return 0, err
	}
	var partitions []int
	var offsets []segmentkafka.OffsetRequest
	for _, entry := range metadata.Topics {
		if entry.Name != topic {
			continue
		}
		if entry.Error != nil {
			return 0, entry.Error
		}
		for _, partition := range entry.Partitions {
			partitions = append(partitions, partition.ID)
			offsets = append(offsets, segmentkafka.FirstOffsetOf(partition.ID), segmentkafka.LastOffsetOf(partition.ID))
		}
	}
	if len(partitions) == 0 {
		return 0, fmt.Errorf("no partitions found for topic %q", topic)
	}
	committed, err := client.OffsetFetch(ctx, &segmentkafka.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: partitions}})
	if err != nil {
		return 0, err
	}
	if committed.Error != nil {
		return 0, committed.Error
	}
	ends, err := client.ListOffsets(ctx, &segmentkafka.ListOffsetsRequest{Topics: map[string][]segmentkafka.OffsetRequest{topic: offsets}})
	if err != nil {
		return 0, err
	}
	groupOffsets := make(map[int]int64, len(partitions))
	for _, partition := range committed.Topics[topic] {
		if partition.Error != nil {
			return 0, partition.Error
		}
		groupOffsets[partition.Partition] = partition.CommittedOffset
	}
	if len(ends.Topics[topic]) != len(partitions) {
		return 0, fmt.Errorf("incomplete offsets for topic %q", topic)
	}
	var lag int64
	for _, partition := range ends.Topics[topic] {
		if partition.Error != nil {
			return 0, partition.Error
		}
		offset, ok := groupOffsets[partition.Partition]
		if !ok {
			offset = partition.FirstOffset
		}
		lag += max(0, partition.LastOffset-max(offset, partition.FirstOffset))
	}
	return lag, nil
}
