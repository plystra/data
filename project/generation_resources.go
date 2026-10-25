package project

import "strings"

// GenerationResourceInputs preserves configured provider choices and provenance.
// Visibility of this Project's own generated providers is an output observation,
// not a generation input. Selected database facts remain unchanged and must pass
// ValidateDatabaseSelections. Callers still recheck the complete original facts.
func GenerationResourceInputs(configured ConfiguredResources) (ConfiguredResources, error) {
	if _, err := ValidateDatabaseSelections(nil, configured.ModulePath, configured); err != nil {
		return ConfiguredResources{}, err
	}
	result := ConfiguredResources{ModulePath: configured.ModulePath, Instances: append([]ConfiguredResource(nil), configured.Instances...)}
	for i := range result.Instances {
		instance := &result.Instances[i]
		if strings.HasPrefix(instance.Provider, configured.ModulePath+"/dataaccess/") {
			instance.ProviderVisible = false
			instance.ResourceID = ""
		}
	}
	return result, nil
}
