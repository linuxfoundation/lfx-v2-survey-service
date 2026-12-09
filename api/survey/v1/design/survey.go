// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package design

import (
	. "goa.design/goa/v3/dsl" //nolint:staticcheck // Goa DSL convention requires dot imports
)

// JWTAuth defines JWT security for the API
var JWTAuth = JWTSecurity("jwt", func() {
	Description("Heimdall JWT authorization")
	Scope("read:projects", "Read project data")
	Scope("manage:projects", "Manage projects")
	Scope("manage:surveys", "Manage surveys")
})

var _ = API("lfx-v2-survey-service", func() {
	Title("LFX V2 - Survey Service")
	Description("Proxy service for ITX survey system")
	Version("1.0")

	Server("survey-api", func() {
		Host("localhost", func() {
			URI("http://localhost:8080")
		})
	})
})

var _ = Service("survey", func() {
	Description("Survey service that proxies to ITX survey API")

	Security(JWTAuth)

	// Common error responses
	Error("BadRequest", BadRequestError, "Bad request")
	Error("Unauthorized", UnauthorizedError, "Unauthorized")
	Error("Forbidden", ForbiddenError, "Forbidden")
	Error("NotFound", NotFoundError, "Not found")
	Error("Conflict", ConflictError, "Conflict")
	Error("InternalServerError", InternalServerError, "Internal server error")
	Error("ServiceUnavailable", ServiceUnavailableError, "Service unavailable")

	Method("schedule_survey", func() {
		Description("Create a scheduled survey for ITX project committee (proxies to ITX POST /surveys/schedule)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("committee_uid", String, "Committee UID to send survey to", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})
			Attribute("is_project_survey", Boolean, "Whether the survey is project-level (true) or global-level (false)")
			Attribute("stage_filter", String, "Project stage filter for global surveys")
			Attribute("creator_username", String, "Ignored. The creator is the authenticated user.")
			Attribute("creator_name", String, "Ignored. The creator's name is resolved from the authenticated user.")
			Attribute("creator_id", String, "Ignored. The creator is the authenticated user.")
			Attribute("survey_monkey_id", String, "SurveyMonkey survey ID")
			Attribute("survey_title", String, "Survey title")
			Attribute("send_immediately", Boolean, "Send immediately (true) or schedule for later (false)")
			Attribute("survey_send_date", String, "Date to send the survey (RFC3339 format)")
			Attribute("survey_cutoff_date", String, "Survey cutoff/end date (RFC3339 format)")
			Attribute("survey_reminder_rate_days", Int, "Days between automatic reminder emails (0 = no reminders)")
			Attribute("email_subject", String, "Email subject line")
			Attribute("email_body", String, "Email body HTML content")
			Attribute("email_body_text", String, "Email body plain text content")
			Attribute("committee_voting_enabled", Boolean, "Whether committee voting is enabled")

			Required("committee_uid")
		})

		Result(SurveyScheduleResult)

		HTTP(func() {
			POST("/surveys")

			Response(StatusCreated)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("get_survey", func() {
		Description("Get survey details (proxies to ITX GET /v2/surveys/{survey_uid})")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("project_uid", String, "Optional LFX Project UID (V2) to filter survey data", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})

			Attribute("project_uids", String, "Optional comma-delimited list of LFX Project UIDs (V2). Should not be combined with project_uid", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11,qa1e8536-a985-4cf5-b981-a170927a1d12")
			})

			Required("survey_uid")
		})

		Result(func() {
			Attribute("survey", SurveyScheduleResult)
			EtagAttribute()
			Required("survey")
		})

		HTTP(func() {
			GET("/surveys/{survey_uid}")
			Param("project_uid")
			Param("project_uids")
			Response(StatusOK, func() {
				Body("survey")
				Header("etag:ETag")
			})
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("update_survey", func() {
		Description("Update survey (proxies to ITX PUT /v2/surveys/{survey_uid}). Only allowed when status is 'disabled'. " +
			"This is a partial update: fields that are omitted or empty are left unchanged, with two exceptions inherited from ITX. " +
			"Omitting survey_reminder_rate_days sets it to 0 (no reminders), and committee_voting_enabled can only be changed to true. " +
			"The request may carry an If-Match header with the ETag returned by GET /surveys/{survey_uid}; the update is then rejected with " +
			"400 when the header is the wildcard * (only a real ETag is accepted) and 412 when the survey changed since that ETag was read. " +
			"Without If-Match the update is unconditional. " +
			"A successful update returns 204 No Content; read the survey again for its new ETag before updating it again. " +
			"Update semantics (see https://github.com/linuxfoundation/lfx-skills/blob/main/skills/lfx-platform-architecture/references/update-semantics-policy.md): " +
			"PUT on this proxied resource is a partial merge, not a full replace. This service forwards only the fields present in the request " +
			"(committee_uid becomes a one-element committees list), and ITX owns how they are merged into the stored survey. " +
			"creator_id and creator_username are always set to the authenticated user, whatever the body says, and survey_uid comes from the path. " +
			"If-Match: a stale ETag returns 412; the wildcard * returns 400; a missing header is accepted and the update is unconditional, " +
			"so this endpoint never returns 428; any other value is passed through to ITX, which decides the outcome.")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Error("PreconditionFailed", PreconditionFailedError, "Precondition failed")

		Payload(func() {
			BearerTokenAttribute()
			IfMatchAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})
			Attribute("committee_uid", String, "Committee UID to send survey to", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})
			Attribute("creator_id", String, "Ignored. The modifier is the authenticated user.")
			Attribute("survey_title", String, "Survey title")
			Attribute("survey_send_date", String, "Date to send the survey (RFC3339 format)")
			Attribute("survey_cutoff_date", String, "Survey cutoff/end date (RFC3339 format)")
			Attribute("survey_reminder_rate_days", Int, "Days between automatic reminder emails (0 = no reminders)")
			Attribute("email_subject", String, "Email subject line")
			Attribute("email_body", String, "Email body HTML content")
			Attribute("email_body_text", String, "Email body plain text content")
			Attribute("committee_voting_enabled", Boolean, "Whether committee voting is enabled")

			Required("survey_uid")
		})

		HTTP(func() {
			PUT("/surveys/{survey_uid}")
			Header("if_match:If-Match")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("PreconditionFailed", StatusPreconditionFailed)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("delete_survey", func() {
		Description("Delete survey (proxies to ITX DELETE /v2/surveys/{survey_uid}). Only allowed when status is 'disabled'")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Required("survey_uid")
		})

		HTTP(func() {
			DELETE("/surveys/{survey_uid}")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("bulk_resend_survey", func() {
		Description("Bulk resend survey emails to select recipients (proxies to ITX POST /v2/surveys/{survey_uid}/bulk_resend)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("recipient_ids", ArrayOf(String), "Array of recipient IDs to resend survey emails to", func() {
				Example([]string{"cba14f40-1636-11ec-9621-0242ac130002", "cba14f40-1636-11ec-9621-0242ac130003"})
			})

			Required("survey_uid", "recipient_ids")
		})

		HTTP(func() {
			POST("/surveys/{survey_uid}/bulk_resend")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("preview_send_survey", func() {
		Description("Preview which recipients, committees, and projects would be affected by a resend (proxies to ITX GET /v2/surveys/{survey_uid}/preview_send)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("committee_uid", String, "Optional committee UID to filter preview", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})

			Required("survey_uid")
		})

		Result(PreviewSendResult)

		HTTP(func() {
			GET("/surveys/{survey_uid}/preview_send")
			Param("committee_uid")
			Response(StatusOK)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("send_missing_recipients", func() {
		Description("Send survey emails to committee members who haven't received it (proxies to ITX POST /v2/surveys/{survey_uid}/send_missing_recipients)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("committee_uid", String, "Optional committee UID to resync only that committee", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})

			Required("survey_uid")
		})

		HTTP(func() {
			POST("/surveys/{survey_uid}/send_missing_recipients")
			Param("committee_uid")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("delete_survey_response", func() {
		Description("Delete survey response - removes recipient from survey and recalculates statistics (proxies to ITX DELETE /v2/surveys/{survey_uid}/responses/{response_id})")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("response_id", String, "Response identifier", func() {
				Example("cba14f40-1636-11ec-9621-0242ac130002")
			})

			Required("survey_uid", "response_id")
		})

		HTTP(func() {
			DELETE("/surveys/{survey_uid}/responses/{response_id}")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("resend_survey_response", func() {
		Description("Resend survey email to a specific user (proxies to ITX POST /v2/surveys/{survey_uid}/responses/{response_id}/resend)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("response_id", String, "Response identifier", func() {
				Example("cba14f40-1636-11ec-9621-0242ac130002")
			})

			Required("survey_uid", "response_id")
		})

		HTTP(func() {
			POST("/surveys/{survey_uid}/responses/{response_id}/resend")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("delete_recipient_group", func() {
		Description("Remove a recipient group (committee, project, or foundation) from survey and recalculate statistics (proxies to ITX DELETE /v2/surveys/{survey_uid}/recipient_group)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("committee_uid", String, "Committee UID to remove (indicates specific committee in project)", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})

			Attribute("project_uid", String, "Project UID to remove (all removals are attached to a project)", func() {
				Example("003170000123XHTAA2")
			})

			Attribute("foundation_id", String, "Foundation ID (indicates project_uid references a foundation and all subprojects should be removed)", func() {
				Example("003170000123XHTAA2")
			})

			Required("survey_uid")
		})

		HTTP(func() {
			DELETE("/surveys/{survey_uid}/recipient_group")
			Param("committee_uid")
			Param("project_uid")
			Param("foundation_id")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("create_exclusion", func() {
		Description("Create a survey or global exclusion (proxies to ITX POST /v2/surveys/exclusion)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("email", String, "Survey responder's email")
			Attribute("user_id", String, "Recipient's user ID")
			Attribute("survey_uid", String, "Survey UID for survey-specific exclusion")
			Attribute("committee_uid", String, "Committee UID for survey-specific exclusion")
			Attribute("global_exclusion", String, "Global exclusion flag")
		})

		Result(ExclusionResult)

		HTTP(func() {
			POST("/surveys/exclusion")
			Response(StatusCreated)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
		})
	})

	Method("delete_exclusion", func() {
		Description("Delete a survey or global exclusion (proxies to ITX DELETE /v2/surveys/exclusion)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("email", String, "Survey responder's email")
			Attribute("user_id", String, "Recipient's user ID")
			Attribute("survey_uid", String, "Survey UID for survey-specific exclusion")
			Attribute("committee_uid", String, "Committee UID for survey-specific exclusion")
			Attribute("global_exclusion", String, "Global exclusion flag")
		})

		HTTP(func() {
			DELETE("/surveys/exclusion")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
		})
	})

	Method("get_exclusion", func() {
		Description("Get exclusion by ID (proxies to ITX GET /v2/surveys/exclusion/{exclusion_id})")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("exclusion_id", String, "Exclusion identifier", func() {
				Example("12345")
			})

			Required("exclusion_id")
		})

		Result(ExtendedExclusionResult)

		HTTP(func() {
			GET("/surveys/exclusion/{exclusion_id}")
			Response(StatusOK)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("InternalServerError", StatusInternalServerError)
		})
	})

	Method("delete_exclusion_by_id", func() {
		Description("Delete exclusion by ID (proxies to ITX DELETE /v2/surveys/exclusion/{exclusion_id})")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("exclusion_id", String, "Exclusion identifier", func() {
				Example("12345")
			})

			Required("exclusion_id")
		})

		HTTP(func() {
			DELETE("/surveys/exclusion/{exclusion_id}")
			Response(StatusNoContent)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("Conflict", StatusConflict)
			Response("InternalServerError", StatusInternalServerError)
		})
	})

	Method("list_survey_responses", func() {
		Description("List individual per-recipient responses for a survey (proxies to ITX GET /v2/surveys/{survey_uid}/responses)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("survey_uid", String, "Survey identifier", func() {
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Attribute("page_token", String, "Opaque pagination token for the next page (omit for first page)", func() {
				Example("page-2-token")
			})

			Attribute("per_page", String, "Maximum number of responses to return per page", func() {
				Example("25")
			})

			Attribute("project_uid", String, "Optional LFX Project UID (V2) to filter responses to a single project", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11")
			})

			Attribute("project_uids", String, "Optional comma-delimited list of LFX Project UIDs (V2) to filter responses. Should not be combined with project_uid", func() {
				Example("qa1e8536-a985-4cf5-b981-a170927a1d11,qa1e8536-a985-4cf5-b981-a170927a1d12")
			})

			Required("survey_uid")
		})

		Result(SurveyResponsesPage)

		HTTP(func() {
			GET("/surveys/{survey_uid}/responses")
			Param("page_token")
			Param("per_page")
			Param("project_uid")
			Param("project_uids")
			Response(StatusOK)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("NotFound", StatusNotFound)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("list_survey_templates", func() {
		Description("List SurveyMonkey survey templates (proxies to ITX GET /v2/surveys/templates)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("project_uid", String, "LFX project UID (v2) used for the writer check", func() {
				Format(FormatUUID)
				Example("7cad5a8d-19d0-41a4-81a6-043453daf9ee")
			})

			Attribute("committee_uid", String, "Optional committee UID (v2); a committee writer may list templates instead of a project writer", func() {
				Format(FormatUUID)
				Example("b03cdbaf-53b1-4d47-bc04-dd7e459dd309")
			})

			Required("project_uid")
		})

		Result(ArrayOf(SurveyTemplate))

		HTTP(func() {
			GET("/surveys/templates")
			Param("project_uid")
			Param("committee_uid")
			Response(StatusOK)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("InternalServerError", StatusInternalServerError)
			Response("ServiceUnavailable", StatusServiceUnavailable)
		})
	})

	Method("validate_email", func() {
		Description("Validate email template body and subject (proxies to ITX POST /v2/surveys/validate_email)")

		Security(JWTAuth, func() {
			Scope("manage:projects")
			Scope("manage:surveys")
		})

		Payload(func() {
			BearerTokenAttribute()

			Attribute("body", String, "Email body template")
			Attribute("subject", String, "Email subject template")
		})

		Result(ValidateEmailResult)

		HTTP(func() {
			POST("/surveys/validate_email")
			Response(StatusOK)
			Response("BadRequest", StatusBadRequest)
			Response("Unauthorized", StatusUnauthorized)
			Response("Forbidden", StatusForbidden)
			Response("InternalServerError", StatusInternalServerError)
		})
	})
})

// Serve OpenAPI spec files for API documentation
var _ = Service("openapi", func() {
	Files("/_survey/openapi.json", "gen/http/openapi.json", func() {
		Meta("swagger:generate", "false")
	})
	Files("/_survey/openapi.yaml", "gen/http/openapi.yaml", func() {
		Meta("swagger:generate", "false")
	})
	Files("/_survey/openapi3.json", "gen/http/openapi3.json", func() {
		Meta("swagger:generate", "false")
	})
	Files("/_survey/openapi3.yaml", "gen/http/openapi3.yaml", func() {
		Meta("swagger:generate", "false")
	})
})
