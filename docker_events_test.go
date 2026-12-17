package main

import (
	"testing"

	"github.com/moby/moby/api/types/events"
	"github.com/stretchr/testify/assert"
)

func TestDockerEventMessage(t *testing.T) {
	tests := []struct {
		name string
		msg  events.Message
		want string
	}{
		{
			name: "header line, then one attribute per line",
			msg: events.Message{
				Type:   events.ContainerEventType,
				Action: events.ActionStart,
				Actor: events.Actor{
					ID: "ad87dfad3b3b",
					Attributes: map[string]string{
						"name":                             "github-runner-1",
						"image":                            "myoung34/github-runner:ubuntu-jammy",
						"maintainer":                       "myoung34@my.apsu.edu",
						"org.opencontainers.image.version": "22.04",
					},
				},
			},
			want: "container start ad87dfad3b3b<br>name=github-runner-1<br>image=myoung34/github-runner:ubuntu-jammy",
		},
		{
			name: "no attributes leaves just the header",
			msg: events.Message{
				Type:   events.ContainerEventType,
				Action: events.ActionStart,
				Actor:  events.Actor{ID: "ad87dfad3b3b"},
			},
			want: "container start ad87dfad3b3b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, dockerEventMessage(tt.msg))
		})
	}
}

func TestFormatDockerActorAttributes(t *testing.T) {
	tests := []struct {
		name string
		attr map[string]string
		want string
	}{
		{
			name: "keeps name and image, drops maintainer and labels",
			attr: map[string]string{
				"name":                             "github-runner-1",
				"image":                            "myoung34/github-runner:ubuntu-jammy@sha256:3f3f",
				"maintainer":                       "myoung34@my.apsu.edu",
				"org.opencontainers.image.version": "22.04",
				"com.docker.swarm.service":         "runner",
			},
			want: "name=github-runner-1<br>image=myoung34/github-runner:ubuntu-jammy@sha256:3f3f",
		},
		{
			name: "keeps name when there is no image",
			attr: map[string]string{"name": "grafana"},
			want: "name=grafana",
		},
		{
			name: "returns empty when no allowed attribute is present",
			attr: map[string]string{"maintainer": "someone@example.com"},
			want: "",
		},
		{
			name: "returns empty for no attributes",
			attr: map[string]string{},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, formatDockerActorAttributes(tt.attr))
		})
	}
}
