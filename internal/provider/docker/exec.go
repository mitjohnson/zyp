package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
)

func (p *Provider) Exec(ctx context.Context, t target.Target, cmd []string, env []string, stdout io.Writer) error {
	containerID := t.Meta["docker.containerID"]
	if containerID == "" {
		return fmt.Errorf("target %s has no container to run in", t.Name)
	}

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

	// The attached connection isn't tied to ctx, so close it on cancellation
	// to unblock StdCopy. Docker doesn't kill the exec'd process when we
	// disconnect; it stops on its next write to the closed stream.
	copyDone := make(chan struct{})
	defer close(copyDone)
	go func() {
		select {
		case <-ctx.Done():
			resp.Close()
		case <-copyDone:
		}
	}()

	var stderrBuf bytes.Buffer
	if _, copyErr := stdcopy.StdCopy(stdout, &stderrBuf, resp.Reader); copyErr != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("exec cancelled: %w", context.Cause(ctx))
		}
		return fmt.Errorf("read exec output: %w", copyErr)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("exec cancelled: %w", context.Cause(ctx))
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
