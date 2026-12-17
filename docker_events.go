package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"
	"github.com/pedropombeiro/qnapexporter/lib/exporter"
	"github.com/pedropombeiro/qnapexporter/lib/notifications"
)

func handleDockerEvents(ctx context.Context, args httpServerArgs, queue *notifications.RetryQueue, exporterStatus *exporter.Status) error {
	exporterStatus.Docker = "Connecting..."

	cli, err := client.New()
	if err != nil {
		exporterStatus.Docker = err.Error()
		args.logger.Println(err)
		return err
	}

	msgs, errs := dockerEvents(ctx, cli, exporterStatus)

	for {
		select {
		case err := <-errs:
			if err != nil {
				exporterStatus.Docker = err.Error()
				args.logger.Println(err)

				select {
				case <-time.After(10 * time.Second):
					// Wait for 10 seconds before retrying connection to Docker daemon
					msgs, errs = dockerEvents(ctx, cli, exporterStatus)
					break
				case <-ctx.Done():
					break
				}
			}
		case msg := <-msgs:
			t := time.Unix(0, msg.TimeNano)
			m := dockerEventMessage(msg)
			exporterStatus.Docker = m
			args.logger.Printf("%v: %s\n", t, m)
			queue.Enqueue(m, t)
		case <-ctx.Done():
			exporterStatus.Docker = "Done"
			return nil
		}
	}
}

func dockerEvents(ctx context.Context, cli *client.Client, exporterStatus *exporter.Status) (<-chan events.Message, <-chan error) {
	opts := client.EventsListOptions{
		Since: "1h",
		Filters: make(client.Filters).Add("event",
			// Containers
			"health_status",
			"kill",
			"restart",
			"start",
			"stop",
			"update",
			// Images
			"delete",
			"import",
			"load",
			"prune",
			// Plugins
			"install",
			"remove",
			// Volumes
			"create",
			"destroy",
		),
	}
	result := cli.Events(ctx, opts)
	exporterStatus.Docker = "Waiting for events"

	return result.Messages, result.Err
}

// dockerEventMessage formats a Docker event as an annotation: the event header
// on the first line, then each kept attribute on its own line. Grafana renders
// annotation text as sanitized HTML, so <br> splits lines.
func dockerEventMessage(msg events.Message) string {
	m := strings.Join([]string{string(msg.Type), string(msg.Action), msg.Actor.ID}, " ")
	if attrs := formatDockerActorAttributes(msg.Actor.Attributes); attrs != "" {
		m += "<br>" + attrs
	}

	return m
}

// dockerEventAttributes lists the actor attributes kept in a Docker event
// annotation. Docker also reports the image maintainer and all image labels,
// which make the annotation too long to read.
var dockerEventAttributes = []string{"name", "image"}

func formatDockerActorAttributes(attr map[string]string) string {
	var parts []string
	for _, k := range dockerEventAttributes {
		v, ok := attr[k]
		if !ok {
			continue
		}

		parts = append(parts, fmt.Sprintf("%s=%s", k, v))
	}

	return strings.Join(parts, "<br>")
}
