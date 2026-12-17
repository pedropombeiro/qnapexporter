package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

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
			want: "(name=github-runner-1,image=myoung34/github-runner:ubuntu-jammy@sha256:3f3f)",
		},
		{
			name: "keeps name when there is no image",
			attr: map[string]string{"name": "grafana"},
			want: "(name=grafana)",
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
