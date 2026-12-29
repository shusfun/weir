package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sort"

	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

const kernelArtifactKind = "kernel-artifact"

func centerNeedsKernel(kernel, arch string) bool {
	return (kernel == "mihomo" || kernel == "sing-box") && runtime.GOOS == "linux" && runtime.GOARCH == arch
}

func kernelArtifactKey(kernel, version, arch string) string {
	return kernel + ":" + version + ":" + arch
}

func (s *Server) kernelArtifact(ctx context.Context, kernel, version, arch string) (contracts.KernelArtifact, error) {
	var artifact contracts.KernelArtifact
	row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kernelArtifactKind), resource.KeyEQ(kernelArtifactKey(kernel, version, arch))).Only(ctx)
	if err != nil {
		return artifact, err
	}
	if err = decodeStrict(row.Data, &artifact); err == nil {
		err = artifact.Validate(kernel, version, arch)
	}
	return artifact, err
}

func (s *Server) saveKernelArtifact(ctx context.Context, artifact contracts.KernelArtifact) error {
	if err := artifact.Validate(artifact.Kernel, artifact.Version, artifact.Arch); err != nil {
		return err
	}
	key := kernelArtifactKey(artifact.Kernel, artifact.Version, artifact.Arch)
	return s.Store.Lock.Do(ctx, "kernel-artifact:"+key, func(ctx context.Context) error {
		previous, err := s.kernelArtifact(ctx, artifact.Kernel, artifact.Version, artifact.Arch)
		if err == nil && (previous.SHA256 != artifact.SHA256 || previous.Size != artifact.Size) {
			return errors.New("kernel_release_digest_changed")
		}
		if err != nil && !ent.IsNotFound(err) {
			return err
		}
		artData, encErr := toMap(artifact)
		if encErr != nil {
			return encErr
		}
		return s.Store.Ent.Resource.Create().SetKind(kernelArtifactKind).SetKey(key).SetData(artData).OnConflictColumns(resource.FieldKind, resource.FieldKey).UpdateNewValues().Exec(ctx)
	})
}

func (s *Server) kernelVersions(ctx context.Context, kernel string) ([]string, error) {
	set := map[string]bool{}
	for _, arch := range []string{"amd64", "arm64"} {
		for _, version := range s.kernelCache().Versions(kernel, arch) {
			set[version] = true
		}
	}
	rows, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(kernelArtifactKind), resource.KeyHasPrefix(kernel+":")).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		var artifact contracts.KernelArtifact
		if err := decodeStrict(row.Data, &artifact); err != nil || artifact.Validate(kernel, artifact.Version, artifact.Arch) != nil || row.Key != kernelArtifactKey(kernel, artifact.Version, artifact.Arch) {
			return nil, errors.New("kernel_artifact_invalid")
		}
		set[artifact.Version] = true
	}
	out := make([]string, 0, len(set))
	for version := range set {
		out = append(out, version)
	}
	for _, version := range out {
		if _, err := kernels.ParseVersion(version); err != nil {
			slog.WarnContext(ctx, "kernel version catalog contains invalid version", "kernel", kernel, "version", version, "err", sanitizeReasonError(err))
		}
	}
	sort.Slice(out, func(i, j int) bool { return compareKernelVersionsDesc(out[i], out[j]) })
	return out, nil
}

func compareKernelVersionsDesc(a, b string) bool {
	_, errA := kernels.ParseVersion(a)
	_, errB := kernels.ParseVersion(b)
	if errA != nil || errB != nil {
		if errA != nil && errB != nil {
			return a < b
		}
		return errA == nil
	}
	if cmp, err := kernels.CompareVersionsStrict(a, b); err == nil && cmp != 0 {
		return cmp > 0
	}
	return a < b
}

func (s *Server) gateDownloadsKernels(ctx context.Context, id int) (bool, error) {
	caps, err := s.Store.Tasks.Capabilities(ctx, id)
	if errors.Is(err, taskqueue.ErrNotFound) {
		return false, errors.New("VPS 尚未声明当前内核安装任务能力")
	}
	if err != nil {
		return false, err
	}
	if caps.Protocol != contracts.AgentProtocol || caps.Tasks[contracts.TaskCoreInstall] != contracts.TaskVersion {
		return false, errors.New("VPS 不支持当前内核安装任务契约，请更新 Gate")
	}
	return true, nil
}

func (s *Server) kernelBinaryRequired(ctx context.Context, kernel, arch string) (bool, error) {
	if centerNeedsKernel(kernel, arch) {
		return true, nil
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).All(ctx)
	if err != nil {
		return false, err
	}
	for _, g := range gates {
		if g.Arch != arch {
			continue
		}
		if _, err := s.gateDownloadsKernels(ctx, g.ID); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (s *Server) kernelPrepared(ctx context.Context, kernel, version, arch string) error {
	if _, _, err := s.kernelCache().Get(kernel, version, arch); err == nil {
		return nil
	}
	required, err := s.kernelBinaryRequired(ctx, kernel, arch)
	if err != nil {
		return err
	}
	if required {
		return fmt.Errorf("%s %s (%s) binary is not cached", kernel, version, arch)
	}
	_, err = s.kernelArtifact(ctx, kernel, version, arch)
	return err
}
