package controlserver

import (
	"context"

	"github.com/FengYuchen1314/anylink/internal/compiler"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// CompileAll loads state and runs the route compiler without persisting.
func CompileAll(ctx context.Context, st *repository.Store) (*compiler.Result, error) {
	nodeMap, linkMap, bundles, refs, err := st.LoadCompileInput(ctx, 0)
	if err != nil {
		return nil, err
	}
	ids := make([]domain.NodeID, 0, len(nodeMap))
	for id := range nodeMap {
		ids = append(ids, id)
	}
	version, err := st.BumpAllConfigVersions(ctx, ids)
	if err != nil {
		return nil, err
	}
	var specs []compiler.NetworkSpec
	for _, b := range bundles {
		specs = append(specs, compiler.NetworkSpec{
			Network: b.Network, Members: b.Members, EdgeIDs: b.EdgeIDs,
		})
	}
	res, err := compiler.Compile(compiler.Input{
		Nodes: nodeMap, Links: linkMap, Networks: specs,
		ControllerEndpoints: refs, ConfigVersion: version,
	})
	if err != nil {
		return nil, err
	}
	if err := compiler.ValidateTraces(res.Traces); err != nil {
		return nil, err
	}
	return res, nil
}

// CompileAndPublish runs the route compiler and stores active desired configs (T10).
func CompileAndPublish(ctx context.Context, st *repository.Store) (*compiler.Result, error) {
	res, err := CompileAll(ctx, st)
	if err != nil {
		return nil, err
	}
	if err := st.PublishCompiledConfigs(ctx, res.Configs); err != nil {
		return nil, err
	}
	return res, nil
}
