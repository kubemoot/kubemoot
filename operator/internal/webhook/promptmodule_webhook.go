/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package webhook

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

// +kubebuilder:webhook:path=/validate-kubemoot-ai-v1alpha1-promptmodule,mutating=false,failurePolicy=fail,sideEffects=None,groups=kubemoot.ai,resources=promptmodules,verbs=create;update,versions=v1alpha1,name=vpromptmodule.kubemoot.ai,admissionReviewVersions=v1

const (
	labelLayer = "kubemoot.ai/layer"
	// labelArchetype names the archetype a PromptModule of an archetype layer belongs to.
	labelArchetype = "kubemoot.ai/archetype"
)

// PromptModuleValidator refuses a PromptModule whose file cannot be read, and one that replaces
// a base-layer file while changing what the runtime depends on in it (its placeholders, its
// markers, its use, the required fields of its schema). Base is required: it reads the base
// layer, the modules labelled base in BaseNamespace.
type PromptModuleValidator struct {
	Base          client.Reader
	BaseNamespace string
}

var _ admission.Validator[*aiv1alpha1.PromptModule] = &PromptModuleValidator{}

func (v *PromptModuleValidator) ValidateCreate(ctx context.Context, pm *aiv1alpha1.PromptModule) (admission.Warnings, error) {
	return nil, v.validate(ctx, pm)
}

func (v *PromptModuleValidator) ValidateUpdate(ctx context.Context, _, pm *aiv1alpha1.PromptModule) (admission.Warnings, error) {
	return nil, v.validate(ctx, pm)
}

func (v *PromptModuleValidator) ValidateDelete(context.Context, *aiv1alpha1.PromptModule) (admission.Warnings, error) {
	return nil, nil
}

// validateLegacy: a module with no spec.file is a system file, so another use needs a file.
func validateLegacy(pm *aiv1alpha1.PromptModule) error {
	if pm.Spec.Use != "" && pm.Spec.Use != string(promptlayers.UseSystem) {
		return fmt.Errorf("spec.use %q needs spec.file: a module with no file is a system file joined into the system prompt", pm.Spec.Use)
	}
	return nil
}

func (v *PromptModuleValidator) validate(ctx context.Context, pm *aiv1alpha1.PromptModule) error {
	if pm.Spec.File == "" {
		return validateLegacy(pm)
	}
	file, err := moduleFile(pm)
	if err != nil {
		return err
	}
	if file.Use == promptlayers.UseSchema {
		if _, err := promptlayers.Required(file.Body); err != nil {
			return fmt.Errorf("file %s: %w", file.Name, err)
		}
	}
	if err := v.checkSignals(ctx, pm, file); err != nil {
		return err
	}
	if pm.Labels[labelLayer] == string(promptlayers.LayerBase) {
		return nil
	}
	return v.checkAgainstBase(ctx, pm, file)
}

// checkAgainstBase refuses a module that replaces a base file and changes what the runtime depends on in it.
func (v *PromptModuleValidator) checkAgainstBase(ctx context.Context, pm *aiv1alpha1.PromptModule, file promptlayers.File) error {
	if v.Base == nil {
		return errors.New("the PromptModule webhook has no reader for the base layer")
	}
	base, found, err := v.baseFile(ctx, file.Name)
	if err != nil || !found {
		return err
	}
	if err := promptlayers.CheckOverride(base, file); err != nil {
		return fmt.Errorf("module %s cannot replace the base file: %w", pm.Name, err)
	}
	return nil
}

func moduleFile(pm *aiv1alpha1.PromptModule) (promptlayers.File, error) {
	return promptlayers.Module{
		Name: pm.Name, File: pm.Spec.File, Use: pm.Spec.Use, Content: pm.Spec.Content,
		Layer: promptlayers.ParseLayer(pm.Labels[labelLayer]),
	}.Resolve()
}

// baseFile finds the base-layer file of the name; found is false when the base layer has none.
func (v *PromptModuleValidator) baseFile(ctx context.Context, name string) (promptlayers.File, bool, error) {
	list := &aiv1alpha1.PromptModuleList{}
	if err := v.Base.List(ctx, list, client.InNamespace(v.BaseNamespace), client.MatchingLabels{labelLayer: string(promptlayers.LayerBase)}); err != nil {
		return promptlayers.File{}, false, fmt.Errorf("reading the base layer: %w", err)
	}
	for i := range list.Items {
		if list.Items[i].Spec.File != name {
			continue
		}
		f, err := moduleFile(&list.Items[i])
		if err != nil {
			return f, false, fmt.Errorf("the base module %s is not readable: %w", list.Items[i].Name, err)
		}
		return f, true, nil
	}
	return promptlayers.File{}, false, nil
}

// checkSignals refuses a behavior file of an archetype whose frontmatter names a signal its archetype
// does not declare. A MootArchetype declares none, so a file of one that names a signal is refused. A
// CrewArchetype that is not installed yet declares nothing to compare with, so its files are admitted:
// a chart may apply them before the archetype.
func (v *PromptModuleValidator) checkSignals(ctx context.Context, pm *aiv1alpha1.PromptModule, file promptlayers.File) error {
	if len(file.Meta.Signals) == 0 {
		return nil
	}
	var declared []string
	switch file.Layer {
	case promptlayers.LayerMootArchetype:
		declared = nil
	case promptlayers.LayerCrewArchetype:
		found, names, err := v.crewArchetypeSignals(ctx, pm.Labels[labelArchetype])
		if err != nil || !found {
			return err
		}
		declared = names
	default:
		return nil
	}
	if bad := promptlayers.UndeclaredSignals(file.Meta.Signals, declared); len(bad) > 0 {
		return fmt.Errorf("file %s names the signal %q, which archetype %q does not declare", file.Name, bad[0], pm.Labels[labelArchetype])
	}
	return nil
}

// crewArchetypeSignals is the signal names a CrewArchetype declares; found is false when it is not installed.
func (v *PromptModuleValidator) crewArchetypeSignals(ctx context.Context, name string) (bool, []string, error) {
	if v.Base == nil {
		return false, nil, errors.New("the PromptModule webhook has no reader for the archetypes")
	}
	arch := &aiv1alpha1.CrewArchetype{}
	if err := v.Base.Get(ctx, client.ObjectKey{Name: name}, arch); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil, nil
		}
		return false, nil, fmt.Errorf("reading CrewArchetype %s: %w", name, err)
	}
	names := make([]string, 0, len(arch.Spec.Signals))
	for _, s := range arch.Spec.Signals {
		names = append(names, s.Name)
	}
	return true, names, nil
}
