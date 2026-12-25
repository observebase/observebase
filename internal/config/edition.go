package config

import "strings"

const (
	editionPrefix       = "OBSERVEBASE_EE_"
	editionLicenseFile  = "OBSERVEBASE_LICENSE_FILE"
	editionAuditKeyFile = "OBSERVEBASE_EE_AUDIT_KEY_FILE"

	editionSAMLMetadataFile    = "OBSERVEBASE_EE_SAML_METADATA_FILE"
	editionSAMLKeyFile         = "OBSERVEBASE_EE_SAML_KEY_FILE"
	editionSAMLLabel           = "OBSERVEBASE_EE_SAML_LABEL"
	editionSAMLIDAttribute     = "OBSERVEBASE_EE_SAML_ID_ATTRIBUTE"
	editionSAMLEmailAttribute  = "OBSERVEBASE_EE_SAML_EMAIL_ATTRIBUTE"
	editionSAMLNameAttribute   = "OBSERVEBASE_EE_SAML_NAME_ATTRIBUTE"
	editionSAMLGroupsAttribute = "OBSERVEBASE_EE_SAML_GROUPS_ATTRIBUTE"

	editionSCIMToken   = "OBSERVEBASE_EE_SCIM_TOKEN" //nolint:gosec // the name of a setting, not a credential
	editionSCIMSubject = "OBSERVEBASE_EE_SCIM_SUBJECT"
)

func EditionLookup(lookup func(string) (string, bool)) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if name != editionLicenseFile && !strings.HasPrefix(name, editionPrefix) {
			return "", false
		}
		return lookup(name)
	}
}

func EditionCommand(environment func(string) (string, bool)) (databaseURL string, lookup func(string) (string, bool), err error) {
	file, err := openSettingsFile(environment)
	if err != nil {
		return "", nil, err
	}
	settings := file.under(environment)
	return get(settings, envDatabaseURL), EditionLookup(settings), nil
}
