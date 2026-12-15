package api

import "testing"

func TestRequestValidators(t *testing.T) {
	t.Run("CreateCredentialRequest requires exactly one secret type", func(t *testing.T) {
		empty := &CreateCredentialRequest{}
		if err := empty.Validate(); err == nil {
			t.Error("empty CreateCredentialRequest.Validate() = nil, want error")
		}

		both := &CreateCredentialRequest{
			APIKey:         "sk-123",
			TLSCertificate: &TLSCertificate{Certificate: "cert", PrivateKey: "key"},
		}
		if err := both.Validate(); err == nil {
			t.Error("both-set CreateCredentialRequest.Validate() = nil, want error")
		}

		valid := &CreateCredentialRequest{APIKey: "sk-123"}
		if err := valid.Validate(); err != nil {
			t.Errorf("valid CreateCredentialRequest.Validate() = %v, want nil", err)
		}
	})

	t.Run("UpdateCredentialRequest rejects empty apiKey or dual secret update", func(t *testing.T) {
		emptyKey := ""
		if err := (&UpdateCredentialRequest{APIKey: &emptyKey}).Validate(); err == nil {
			t.Error("empty apiKey UpdateCredentialRequest.Validate() = nil, want error")
		}

		nonEmptyKey := "sk-456"
		both := &UpdateCredentialRequest{
			APIKey:         &nonEmptyKey,
			TLSCertificate: &TLSCertificate{Certificate: "cert", PrivateKey: "key"},
		}
		if err := both.Validate(); err == nil {
			t.Error("dual secret UpdateCredentialRequest.Validate() = nil, want error")
		}

		if err := (&UpdateCredentialRequest{DisplayName: "renamed"}).Validate(); err != nil {
			t.Errorf("metadata-only UpdateCredentialRequest.Validate() = %v, want nil", err)
		}
	})

	t.Run("ListAccessLogsRequest rejects mutually exclusive modelOnly and mcpOnly", func(t *testing.T) {
		if err := (&ListAccessLogsRequest{ModelOnly: true, MCPOnly: true}).Validate(); err == nil {
			t.Error("both-true ListAccessLogsRequest.Validate() = nil, want error")
		}

		if err := (&ListAccessLogsRequest{ModelOnly: true}).Validate(); err != nil {
			t.Errorf("modelOnly-only ListAccessLogsRequest.Validate() = %v, want nil", err)
		}
	})
}
