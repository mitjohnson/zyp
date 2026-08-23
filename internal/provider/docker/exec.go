package docker

import (
	"bytes"
	"context"
	"fmt"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
)

func (p *Provider) Exec(ctx context.Context, containerID string, cmd []string, env []string) (stdout, stderr []byte, err error) {
	created, err := p.cli.ContainerExecCreate(ctx, containerID, container.ExecOptions{
		Cmd:          cmd,
		Env:          env,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("create exec: %w", err)
	}

	resp, err := p.cli.ContainerExecAttach(ctx, created.ID, container.ExecAttachOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("attach exec: %w", err)
	}
	defer resp.Close()

	var stdoutBuf, stderrBuf bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdoutBuf, &stderrBuf, resp.Reader); err != nil {
		return nil, nil, fmt.Errorf("read exec output: %w", err)
	}

	inspect, err := p.cli.ContainerExecInspect(ctx, created.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect exec: %w", err)
	}
	if inspect.ExitCode != 0 {
		return nil, nil, fmt.Errorf("exec %v exited %d: %s", cmd, inspect.ExitCode, stderrBuf.String())
	}

	return stdoutBuf.Bytes(), stderrBuf.Bytes(), nil
}
