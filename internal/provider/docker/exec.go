package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
)

func (p *Provider) Exec(ctx context.Context, containerID string, cmd []string, env []string, stdout io.Writer) error {
	created, createExecErr := p.cli.ContainerExecCreate(ctx, containerID, container.ExecOptions{
		Cmd:          cmd,
		Env:          env,
		AttachStdout: true,
		AttachStderr: true,
	})
	if createExecErr != nil {
		return fmt.Errorf("create exec: %w", createExecErr)
	}

	resp, attachErr := p.cli.ContainerExecAttach(ctx, created.ID, container.ExecAttachOptions{})
	if attachErr != nil {
		return fmt.Errorf("attach exec: %w", attachErr)
	}
	defer resp.Close()

	var stderrBuf bytes.Buffer
	if _, copyErr := stdcopy.StdCopy(stdout, &stderrBuf, resp.Reader); copyErr != nil {
		return fmt.Errorf("read exec output: %w", copyErr)
	}

	inspect, inspectErr := p.cli.ContainerExecInspect(ctx, created.ID)
	if inspectErr != nil {
		return fmt.Errorf("inspect exec: %w", inspectErr)
	}
	if inspect.ExitCode != 0 {
		return fmt.Errorf("exec %v exited %d: %s", cmd, inspect.ExitCode, stderrBuf.String())
	}

	return nil
}
