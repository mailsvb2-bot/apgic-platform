package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

type academyStore interface {
	AcademyCreateCourse(string, academy.Course) (academy.Course, error)
	AcademyNewVersion(string, string) (academy.Course, error)
	AcademyAddModule(string, string, string, academy.Module) (academy.Module, error)
	AcademyAddLesson(string, string, string, string, academy.Lesson) (academy.Lesson, error)
	AcademyPublish(string, string, string) (academy.Course, error)
	AcademyDeclareOriginalRights(string, string, string, string) (academy.OriginalRightsDeclaration, error)
	AcademyCatalog() ([]academy.Course, error)
	AcademyEnroll(string, string) (academy.Enrollment, error)
	AcademyLearning(string, string) ([]academy.Lesson, error)
	AcademyMarkProgress(string, string, string) error
	AcademyComplete(string, string) (academy.Certificate, error)
	AcademyVerify(string) (map[string]any, error)
	AcademySubmitAttempt(string, string, string, string) (academy.Attempt, error)
	AcademyEvaluateAttempt(string, string, string, int) (academy.Attempt, error)
	AcademyAuthorCourses(string) ([]academy.Course, error)
	AcademyOutline(string, string, string) (map[string]any, error)
	AcademyMyEnrollments(string) ([]academy.Enrollment, error)
	AcademyPendingReviews(string) ([]academy.ReviewAttempt, error)
}

func registerAcademy(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionConfigErr error) {
	registerAcademyCourseAccess(mux, store, sessions, sessionConfigErr)
	registerAcademyCourseOffers(mux, store, sessions, sessionConfigErr)
	registerAcademyBankNotificationFromStore(mux, store)
	registerAcademyBankOrderStatus(mux, store, sessions, sessionConfigErr)
	registerAcademyLearnerCertificates(mux, store, sessions, sessionConfigErr)
	registerAcademyAuthorProducts(mux, store, sessions, sessionConfigErr)
	registerAcademyStandaloneDraft(mux, store, sessions, sessionConfigErr)
	registerAcademyCloudMedia(mux, store, sessions, sessionConfigErr)
	registerAcademyCloudBrowser(mux, store, sessions, sessionConfigErr)
	registerAcademyYandexOAuth(mux, store, sessions, sessionConfigErr)
	registerAcademyLearnerVideoManifest(mux, store, sessions, sessionConfigErr)
	registerAcademyVideoStream(mux, store, sessions, sessionConfigErr)
	registerAcademyHistoryExport(mux, store, sessions, sessionConfigErr)
	registerAcademyNotificationPreferences(mux, store, sessions, sessionConfigErr)
	registerAcademyAppeals(mux, store, sessions, sessionConfigErr)
	registerAcademyEducationalOutcomes(mux, store, sessions, sessionConfigErr)
	registerAcademySchedules(mux, store, sessions, sessionConfigErr)
	registerAcademyPrerequisites(mux, store, sessions, sessionConfigErr)
	registerAcademyCurriculumRequests(mux, store, sessions, sessionConfigErr)
	registerAcademyPublicationReadback(mux, store, sessions, sessionConfigErr)
	registerAcademyLearnerAttempts(mux, store, sessions, sessionConfigErr)
	mux.HandleFunc("GET /v1/academy/courses", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeDemandError(w, r, 503, "ACADEMY_UNAVAILABLE", "Обучение недоступно.", true, nil)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q) > 2 || (q.Has("selected") && (q.Has("after") || q.Has("q"))) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		for key, values := range q {
			if len(values) != 1 || (key != "after" && key != "selected" && key != "q") ||
				(key == "after" && !academy.ValidPublicCatalogCursor(values[0])) ||
				(key == "selected" && !academy.ValidPublicCourseID(values[0])) {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if q.Has("q") {
			term, valid := academy.NormalizePublicCatalogQuery(q.Get("q"))
			if !valid {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			owner, ok := store.(interface {
				AcademyCatalogSearchPage(string, string, int) (academy.PublicCourseCatalogPage, error)
			})
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			page, err := owner.AcademyCatalogSearchPage(q.Get("after"), term, 100)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, page)
			return
		}
		if owner, ok := store.(interface {
			AcademyCatalogPage(string, string, int) (academy.PublicCourseCatalogPage, error)
		}); ok {
			page, err := owner.AcademyCatalogPage(q.Get("after"), q.Get("selected"), 100)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, page)
			return
		}
		if len(q) != 0 {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		courses, err := store.AcademyCatalog()
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"courses": courses})
	})
	mux.HandleFunc("POST /v1/academy/courses", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		var input academy.Course
		if !academyRead(w, r, &input) {
			return
		}
		course, err := store.AcademyCreateCourse(identity, input)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, course)
	})
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != identity {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		var course academy.Course
		var err error
		if sources := r.Header.Values("X-Academy-Source-Version"); len(sources) > 0 {
			if len(sources) != 1 || !academyUUID(sources[0]) {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			if r.Header.Get("X-Academy-Identity") != identity {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			conditional, ok := store.(interface {
				AcademyNewVersionFrom(string, string, string) (academy.Course, error)
			})
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			course, err = conditional.AcademyNewVersionFrom(identity, r.PathValue("courseID"), sources[0])
		} else {
			course, err = store.AcademyNewVersion(identity, r.PathValue("courseID"))
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, course)
	})
	addModule := func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		var input academy.Module
		if !academyRead(w, r, &input) {
			return
		}
		var module academy.Module
		var err error
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			if r.Header.Get("X-Academy-Identity") != identity {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			if !academyUUID(key) || !academyUUID(r.PathValue("courseID")) || !academyUUID(r.PathValue("versionID")) || (r.PathValue("moduleID") != "" && !academyUUID(r.PathValue("moduleID"))) {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			exact, ok := store.(academyCurriculumRequestStore)
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			module, err = exact.AcademyAddModuleWithRequest(identity, r.PathValue("courseID"), r.PathValue("versionID"), input, key)
		} else {
			module, err = store.AcademyAddModule(identity, r.PathValue("courseID"), r.PathValue("versionID"), input)
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, module)
	}
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/modules", addModule)
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/modules/confirmed-owner", requireCurriculumRequest(addModule))

	addLesson := func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		var input academy.Lesson
		if !academyRead(w, r, &input) {
			return
		}
		var lesson academy.Lesson
		var err error
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			if r.Header.Get("X-Academy-Identity") != identity {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			if !academyUUID(key) || !academyUUID(r.PathValue("courseID")) || !academyUUID(r.PathValue("versionID")) || (r.PathValue("moduleID") != "" && !academyUUID(r.PathValue("moduleID"))) {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			exact, ok := store.(academyCurriculumRequestStore)
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			lesson, err = exact.AcademyAddLessonWithRequest(identity, r.PathValue("courseID"), r.PathValue("versionID"), r.PathValue("moduleID"), input, key)
		} else {
			lesson, err = store.AcademyAddLesson(identity, r.PathValue("courseID"), r.PathValue("versionID"), r.PathValue("moduleID"), input)
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, lesson)
	}
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/modules/{moduleID}/lessons", addLesson)
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/modules/{moduleID}/lessons/confirmed-owner", requireCurriculumRequest(addLesson))

	// Exact-version rights status is author-only and is read from the canonical
	// Academy storage. Returning to an editor never erases signed attestation.
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/versions/{versionID}/rights/original", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		reader, ok := store.(interface {
			AcademyOriginalRightsStatus(string, string, string) (bool, string, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		confirmed, provenance, err := reader.AcademyOriginalRightsStatus(actor, r.PathValue("courseID"), r.PathValue("versionID"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, map[string]any{"confirmed": confirmed, "provenance_ref": provenance})
	})
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/rights/original", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		var input struct {
			ProvenanceRef string `json:"provenance_ref"`
			Acknowledged  bool   `json:"acknowledged"`
		}
		if !academyRead(w, r, &input) {
			return
		}
		if !input.Acknowledged {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		result, err := store.AcademyDeclareOriginalRights(actor, r.PathValue("courseID"),
			r.PathValue("versionID"), input.ProvenanceRef)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusCreated, result)
	})
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/publish", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		course, err := store.AcademyPublish(identity, r.PathValue("courseID"), r.PathValue("versionID"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, course)
	})

	mux.HandleFunc("POST /v1/academy/courses/{courseID}/enroll", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Checkout-Identity"); expected != "" && expected != identity {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		enrollment, err := store.AcademyEnroll(identity, r.PathValue("courseID"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusCreated, enrollment)
	})
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/enroll-free", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if len(r.Header.Values("X-Academy-Identity")) != 1 || r.Header.Get("X-Academy-Identity") != identity ||
			!liveMutationAllowed(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Origin") == "") {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		var input struct {
			VersionID string `json:"version_id"`
		}
		if !academyRead(w, r, &input) {
			return
		}
		if !academyUUID(input.VersionID) || r.URL.RawQuery != "" {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		owner, ok := store.(interface {
			AcademyEnrollFree(string, string, string) (academy.Enrollment, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		enrollment, err := owner.AcademyEnrollFree(identity, r.PathValue("courseID"), input.VersionID)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, enrollment)
	})
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/enroll-free", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if len(r.Header.Values("X-Academy-Identity")) != 1 || r.Header.Get("X-Academy-Identity") != identity {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q) != 1 || len(q["version_id"]) != 1 || !academyUUID(q.Get("version_id")) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		owner, ok := store.(interface {
			AcademyReadFreeEnrollment(string, string, string) (academy.Enrollment, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		enrollment, err := owner.AcademyReadFreeEnrollment(identity, r.PathValue("courseID"), q.Get("version_id"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, enrollment)
	})
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/enroll-purchase", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if len(r.Header.Values("X-Checkout-Identity")) != 1 || r.Header.Get("X-Checkout-Identity") != identity {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q, parseErr := url.ParseQuery(r.URL.RawQuery)
		version := q.Get("version_id")
		if parseErr != nil || len(q) < 2 || len(q) > 3 || (len(q) == 3 && (len(q["version_id"]) != 1 || !academyUUID(version))) || len(q["order_id"]) != 1 || len(q["entitlement_id"]) != 1 || !academyUUID(q.Get("order_id")) || !academyUUID(q.Get("entitlement_id")) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		owner, ok := store.(interface {
			AcademyReadPurchasedEnrollment(string, string, string, string) (academy.Enrollment, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		var enrollment academy.Enrollment
		var err error
		if version != "" {
			versionOwner, supported := store.(interface {
				AcademyReadPurchasedEnrollmentVersion(string, string, string, string, string) (academy.Enrollment, error)
			})
			if !supported {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			enrollment, err = versionOwner.AcademyReadPurchasedEnrollmentVersion(identity, r.PathValue("courseID"), q.Get("order_id"), q.Get("entitlement_id"), version)
		} else {
			enrollment, err = owner.AcademyReadPurchasedEnrollment(identity, r.PathValue("courseID"), q.Get("order_id"), q.Get("entitlement_id"))
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, enrollment)
	})
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/enroll-purchase", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if !liveMutationAllowed(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Origin") == "") || len(r.Header.Values("X-Checkout-Identity")) != 1 || r.Header.Get("X-Checkout-Identity") != identity {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		var input struct {
			OrderID       string `json:"order_id"`
			EntitlementID string `json:"entitlement_id"`
			VersionID     string `json:"version_id,omitempty"`
		}
		if !academyRead(w, r, &input) {
			return
		}
		if !academyUUID(input.OrderID) || !academyUUID(input.EntitlementID) || (input.VersionID != "" && !academyUUID(input.VersionID)) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		owner, ok := store.(interface {
			AcademyEnrollPurchased(string, string, string, string) (academy.Enrollment, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		var enrollment academy.Enrollment
		var err error
		if input.VersionID != "" {
			versionOwner, supported := store.(interface {
				AcademyEnrollPurchasedVersion(string, string, string, string, string) (academy.Enrollment, error)
			})
			if !supported {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			enrollment, err = versionOwner.AcademyEnrollPurchasedVersion(identity, r.PathValue("courseID"), input.OrderID, input.EntitlementID, input.VersionID)
		} else {
			enrollment, err = owner.AcademyEnrollPurchased(identity, r.PathValue("courseID"), input.OrderID, input.EntitlementID)
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, enrollment)
	})
	mux.HandleFunc("GET /v1/academy/enrollments/{enrollmentID}/learn", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		lessons, err := store.AcademyLearning(identity, r.PathValue("enrollmentID"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, map[string]any{"lessons": lessons})
	})
	completeLesson := func(requireExpected bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if store == nil {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
			if !ok {
				return
			}
			expected := r.Header.Get("X-Academy-Identity")
			if (requireExpected && expected != identity) || (expected != "" && expected != identity) {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			err := store.AcademyMarkProgress(identity, r.PathValue("enrollmentID"), r.PathValue("lessonID"))
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			writeJSON(w, http.StatusOK, map[string]string{"state": "COMPLETED"})
		}
	}
	mux.HandleFunc("POST /v1/academy/enrollments/{enrollmentID}/lessons/{lessonID}/complete", completeLesson(false))
	mux.HandleFunc("POST /v1/academy/enrollments/{enrollmentID}/lessons/{lessonID}/complete/confirmed-owner", completeLesson(true))
	completeEnrollment := func(requireExpected bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if store == nil {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
			if !ok {
				return
			}
			expected := r.Header.Get("X-Academy-Identity")
			if (requireExpected && expected != identity) || (expected != "" && expected != identity) {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			certificate, err := store.AcademyComplete(identity, r.PathValue("enrollmentID"))
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			writeJSON(w, http.StatusCreated, certificate)
		}
	}
	// The strict route is intentionally distinct so a new client cannot POST
	// to an older server that silently ignores the expected account header.
	// Both routes use the same canonical completion owner.
	mux.HandleFunc("POST /v1/academy/enrollments/{enrollmentID}/complete", completeEnrollment(false))
	mux.HandleFunc("POST /v1/academy/enrollments/{enrollmentID}/complete/confirmed-owner", completeEnrollment(true))
	mux.HandleFunc("GET /v1/academy/certificates/verify/{token}", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		certificate, err := store.AcademyVerify(r.PathValue("token"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, certificate)
	})

	mux.HandleFunc("POST /v1/academy/enrollments/{enrollmentID}/assessments/{lessonID}/attempts", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		var input struct {
			Response          string `json:"response"`
			ExpectedAttemptNo *int   `json:"expected_attempt_no,omitempty"`
		}
		if !academyRead(w, r, &input) {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != identity {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		var attempt academy.Attempt
		var err error
		if input.ExpectedAttemptNo == nil {
			attempt, err = store.AcademySubmitAttempt(identity, r.PathValue("enrollmentID"), r.PathValue("lessonID"), input.Response)
		} else {
			submitter, available := store.(interface {
				AcademySubmitAttemptExpected(string, string, string, string, int) (academy.Attempt, error)
			})
			if !available {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			attempt, err = submitter.AcademySubmitAttemptExpected(identity, r.PathValue("enrollmentID"), r.PathValue("lessonID"), input.Response, *input.ExpectedAttemptNo)
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusCreated, attempt)
	})
	evaluate := func(requireExpected bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			if store == nil {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			identity, ok := academyIdentity(w, r, sessions, sessionConfigErr)
			if !ok {
				return
			}
			if expected := r.Header.Get("X-Academy-Identity"); (requireExpected && expected != identity) || (expected != "" && expected != identity) {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			if requireExpected && !academyUUID(r.PathValue("attemptID")) {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			var input struct {
				Score       *int   `json:"score"`
				EvidenceRef string `json:"evidence_ref"`
			}
			if !academyRead(w, r, &input) {
				return
			}
			if input.Score == nil {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			attempt, err := store.AcademyEvaluateAttempt(identity, r.PathValue("attemptID"), input.EvidenceRef, *input.Score)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			writeJSON(w, http.StatusOK, attempt)
		}
	}
	mux.HandleFunc("POST /v1/academy/attempts/{attemptID}/evaluate", evaluate(false))
	mux.HandleFunc("POST /v1/academy/attempts/{attemptID}/evaluate/confirmed-owner", evaluate(true))

	mux.HandleFunc("GET /v1/academy/my-courses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		expected := r.Header.Get("X-Academy-Identity")
		if expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q, qerr := url.ParseQuery(r.URL.RawQuery)
		if qerr != nil {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		after, selected := q.Get("after"), q.Get("selected")
		for key, values := range q {
			if (key != "after" && key != "selected") || len(values) != 1 || values[0] == "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if (after != "" && !academyUUID(after)) || (selected != "" && !academyUUID(selected)) || (after != "" && selected != "") {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		if after != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		if owner, supported := store.(interface {
			AcademyAuthorCoursePage(string, string, string, int) (academy.AuthorCoursePage, error)
		}); supported {
			page, err := owner.AcademyAuthorCoursePage(actor, after, selected, 100)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, 200, page)
			return
		}
		if after != "" || selected != "" {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		courses, err := store.AcademyAuthorCourses(actor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"courses": courses})
	})

	mux.HandleFunc("GET /v1/academy/courses/{courseID}/versions/{versionID}/outline", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		outline, err := store.AcademyOutline(actor, r.PathValue("courseID"), r.PathValue("versionID"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, outline)
	})
	mux.HandleFunc("GET /v1/academy/my-enrollments", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q := r.URL.Query()
		after, selected := q.Get("after"), q.Get("selected")
		for key, values := range q {
			if (key != "after" && key != "selected") || len(values) != 1 || values[0] == "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if (after != "" && !academyUUID(after)) || (selected != "" && !academyUUID(selected)) || (after != "" && selected != "") {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		if owner, supported := store.(interface {
			AcademyEnrollmentPage(string, string, string, int) (academy.EnrollmentPage, error)
		}); supported {
			page, err := owner.AcademyEnrollmentPage(actor, after, selected, 100)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, 200, page)
			return
		}
		if after != "" || selected != "" {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		enrollments, err := store.AcademyMyEnrollments(actor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"enrollments": enrollments})
	})

	mux.HandleFunc("GET /v1/academy/review/attempts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		after, selected := r.URL.Query().Get("after"), r.URL.Query().Get("selected")
		if (after != "" && !academyUUID(after)) || (selected != "" && !academyUUID(selected)) || (after != "" && selected != "") {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		if (after != "" || selected != "") && r.Header.Get("X-Academy-Identity") != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		if owner, supported := store.(interface {
			AcademyPendingReviewPage(string, string, string, int) (academy.AuthorReviewPage, error)
		}); supported {
			page, err := owner.AcademyPendingReviewPage(actor, after, selected, 100)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, 200, page)
			return
		}
		if after != "" || selected != "" {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		attempts, err := store.AcademyPendingReviews(actor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, map[string]any{"identity_id": actor, "attempts": attempts})
	})

	mux.HandleFunc("GET /v1/academy/author/report", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		author, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		expected := r.Header.Values("X-Academy-Identity")
		if len(expected) > 1 || (len(expected) == 1 && expected[0] != author) {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		for k, v := range query {
			if (k != "after" && k != "limit") || len(v) != 1 || v[0] == "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		after, limit := query.Get("after"), 100
		if raw := query.Get("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
			if err != nil {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if after != "" && len(expected) != 1 {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		if limit < 1 || limit > 100 || (after != "" && !academyUUID(after)) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		if reporter, ok := store.(interface {
			AcademyAuthorReportPage(string, string, int) (academy.AuthorReport, error)
		}); ok {
			report, e := reporter.AcademyAuthorReportPage(author, after, limit)
			if e != nil {
				academyHTTPError(w, r, e)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			writeJSON(w, http.StatusOK, report)
			return
		}
		if len(query) > 0 {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		reporter, ok := store.(interface {
			AcademyAuthorReport(string) (academy.AuthorReport, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		report, err := reporter.AcademyAuthorReport(author)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, report)
	})
	registerAcademySellerBankHistory(mux, store, sessions, sessionConfigErr)
	registerAcademyCohorts(mux, store, sessions, sessionConfigErr)
}

// Academy requires an authenticated signed Identity on every private route,
// including conformance instances that intentionally run without a signing key.
// Never fall back to untrusted client-provided identity or a blank principal.
func academyIdentity(w http.ResponseWriter, r *http.Request, sessions *clientSessionManager, sessionConfigErr error) (string, bool) {
	if sessionConfigErr != nil || sessions == nil {
		writeDemandError(w, r, http.StatusServiceUnavailable, "ACADEMY_SESSION_UNAVAILABLE", "Подписанная сессия недоступна.", true, nil)
		return "", false
	}
	identity, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
	if !ok || identity == "" {
		return "", false
	}
	// Authenticate before validating private resource identifiers, preserving
	// the canonical 401/503 response for unauthenticated requests.
	// Once authenticated, reject malformed UUIDs before PostgreSQL casts.
	for _, key := range []string{"courseID", "versionID", "moduleID", "enrollmentID", "lessonID", "attemptID", "cohortID"} {
		if value := r.PathValue(key); value != "" && !academyUUID(value) {
			writeDemandError(w, r, http.StatusBadRequest, "ACADEMY_INVALID", "Некорректный идентификатор ресурса.", false, nil)
			return "", false
		}
	}
	return identity, true
}

func academyRead(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeDemandError(w, r, 400, "ACADEMY_INVALID", "Некорректный формат запроса.", false, nil)
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeDemandError(w, r, 400, "ACADEMY_INVALID", "Ожидается ровно один JSON-объект.", false, nil)
		return false
	}
	return true
}
func academyHTTPError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusServiceUnavailable
	code := "ACADEMY_UNAVAILABLE"
	message := "Образовательный контур временно недоступен."
	switch {
	case errors.Is(err, academy.ErrInvalid):
		status = 400
		code = "ACADEMY_INVALID"
		message = "Проверьте данные курса."
	case errors.Is(err, academy.ErrNotFound):
		status = 404
		code = "ACADEMY_NOT_FOUND"
		message = "Образовательный ресурс не найден."
	case errors.Is(err, academy.ErrDenied):
		status = 403
		code = "ACADEMY_ACCESS_DENIED"
		message = "Недостаточно полномочий."
	case errors.Is(err, academy.ErrEntitlement):
		status = 402
		code = "ACADEMY_ENTITLEMENT_REQUIRED"
		message = "Необходимо подтверждённое право доступа."
	case errors.Is(err, academy.ErrState):
		status = 409
		code = "ACADEMY_STATE_CONFLICT"
		message = "Недопустимое изменение состояния."
	case errors.Is(err, academy.ErrConflict):
		status = 409
		code = "ACADEMY_CONFLICT"
		message = "Конфликт конкурентного изменения."
	}
	writeDemandError(w, r, status, code, message, status >= 500, nil)
}

var academyUUIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func academyUUID(value string) bool { return academyUUIDPattern.MatchString(value) }
