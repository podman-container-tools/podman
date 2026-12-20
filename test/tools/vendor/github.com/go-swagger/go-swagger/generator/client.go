// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"context"
	"errors"
	"maps"
	"os"
	"path"

	"golang.org/x/sync/errgroup"

	"github.com/go-openapi/swag/jsonutils"
	"github.com/go-swagger/go-swagger/generator/internal/pkgnames"
	"github.com/go-swagger/go-swagger/generator/internal/specs"
)

// GenerateClient generates a client library for a swagger spec document.
func GenerateClient(name string, modelNames, operationIDs []string, opts *GenOpts) error {
	if err := opts.Prepare(); err != nil {
		return err
	}

	specDoc, analyzed, err := analyzeSpec(opts)
	if err != nil {
		return err
	}

	models, err := specs.GatherModels(specDoc, modelNames)
	if err != nil {
		return err
	}

	operations := gatherOperations(opts, analyzed, operationIDs)
	if len(operations) == 0 {
		return errors.New("no operations were selected")
	}

	mangler := opts.LanguageOpts.Mangler

	generator := appGenerator{
		Name:              appNameOrDefault(opts.LanguageOpts, specDoc, name, defaultClientName),
		SpecDoc:           specDoc,
		Analyzed:          analyzed,
		Models:            models,
		Operations:        operations,
		Target:            opts.Target,
		DumpData:          opts.DumpData,
		Package:           opts.LanguageOpts.ManglePackageName(opts.ClientPackage, defaultClientTarget),
		APIPackage:        opts.LanguageOpts.ManglePackagePath(opts.APIPackage, defaultOperationsTarget),
		ModelsPackage:     opts.LanguageOpts.ManglePackagePath(opts.ModelPackage, defaultModelsTarget),
		ServerPackage:     opts.LanguageOpts.ManglePackagePath(opts.ServerPackage, defaultServerTarget),
		ClientPackage:     opts.LanguageOpts.ManglePackagePath(opts.ClientPackage, defaultClientTarget),
		OperationsPackage: opts.LanguageOpts.ManglePackagePath(opts.ClientPackage, defaultClientTarget),
		Principal:         pkgnames.PrincipalAlias(opts.Principal),
		DefaultScheme:     opts.DefaultScheme,
		DefaultProduces:   opts.DefaultProduces,
		DefaultConsumes:   opts.DefaultConsumes,
		GenOpts:           opts,
		mangler:           mangler,
	}
	generator.Receiver = "o"
	return opts.summarize((&clientGenerator{generator}).Generate())
}

type clientGenerator struct {
	appGenerator
}

//nolint:gocognit // maintainers: indeed, may have to be refactored
func (c *clientGenerator) Generate() error {
	importTarget, err := c.GenOpts.LanguageOpts.BaseImport(c.Target)
	if err != nil {
		return errTarget(c.Target, err)
	}

	app, err := c.makeCodegenApp()
	if err != nil {
		return err
	}

	// the cli templates refer to the client and cli packages as "client" and "cli", whatever their path
	lang := c.GenOpts.LanguageOpts
	clientPath := path.Join(importTarget, c.ClientPackage)
	if c.GenOpts.IncludeCLI {
		app.DefaultImports["cli"] = path.Join(importTarget, lang.ManglePackagePath(c.GenOpts.CliPackage, defaultCliTarget))
	}
	app.DefaultImports["client"] = clientPath
	// operations without a tag package live in the API package, below the client package
	app.DefaultImports[lang.ManglePackageName(c.APIPackage, defaultOperationsTarget)] = path.Join(clientPath, c.APIPackage)

	// a model file leaves out its own package: the cli model files need it back
	modelImports, err := newImportsBuilder(c.GenOpts).defaultImports()
	if err != nil {
		return err
	}

	for i := range app.Models {
		di := app.Models[i].DefaultImports
		maps.Copy(di, modelImports)
		di["client"] = clientPath
	}

	if c.DumpData {
		var dynamicApp any
		if err := jsonutils.FromDynamicJSON(app, &dynamicApp); err != nil {
			return err
		}

		return dumpData(os.Stdout, dynamicApp)
	}

	limit := max(c.GenOpts.Parallel, 1)
	if c.GenOpts.IncludeModel {
		genGroup, _ := errgroup.WithContext(context.Background())
		genGroup.SetLimit(limit)

		for _, mod := range app.Models {
			if mod.IsStream {
				continue
			}

			genGroup.Go(func() error {
				if err := newRenderer(c.GenOpts).renderDefinition(&mod); err != nil {
					return err
				}

				return nil
			})
		}

		if err := genGroup.Wait(); err != nil {
			return err
		}
	}

	if c.GenOpts.IncludeHandler {
		genGroup, _ := errgroup.WithContext(context.Background())
		genGroup.SetLimit(limit)

		for _, g := range app.OperationGroups {
			opg := g
			for _, o := range opg.Operations {
				op := o
				genGroup.Go(func() error {
					if err := newRenderer(c.GenOpts).renderOperation(&op); err != nil {
						return err
					}

					return nil
				})
			}

			if err := genGroup.Wait(); err != nil {
				return err
			}

			if err := newRenderer(c.GenOpts).renderOperationGroup(&opg); err != nil {
				return err
			}
		}
	}

	if c.GenOpts.IncludeSupport {
		if err := newRenderer(c.GenOpts).renderApplication(&app); err != nil {
			return err
		}
	}

	return nil
}
