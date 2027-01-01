package main

import (
	"context"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Triggers are read from the stored document and not from the compiled workflow. These
// two have them read a switch or a number that was written as text as a run does.

// readingTexts is an extractor of triggers that is given such a document.
func readingTexts[Found any](catalog workflow.Catalog, extract func(workflow.Document) Found) func(workflow.Document) Found {
	return func(document workflow.Document) Found { return extract(workflow.ReadTexts(document, catalog)) }
}

type versionLoader interface {
	GetVersionByID(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (workflow.Version, error)
}

// versionsReadingTexts loads the version that a poll or a consumer runs for.
type versionsReadingTexts struct {
	versions versionLoader
	catalog  workflow.Catalog
}

func (loader versionsReadingTexts) GetVersionByID(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (workflow.Version, error) {
	version, err := loader.versions.GetVersionByID(ctx, tenant, workflowID, versionID)
	version.Document = workflow.ReadTexts(version.Document, loader.catalog)
	return version, err
}
