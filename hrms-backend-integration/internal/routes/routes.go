package routes

import (
	"context"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	swaggerui "github.com/swaggest/swgui/v5emb"
	"github.com/wil/hrms/docs"
	"github.com/wil/hrms/internal/assets"
	"github.com/wil/hrms/internal/attendance"
	"github.com/wil/hrms/internal/auth"
	"github.com/wil/hrms/internal/expenses"
	"github.com/wil/hrms/internal/handlers"
	"github.com/wil/hrms/internal/leave"
	"github.com/wil/hrms/internal/notifications"
	"github.com/wil/hrms/internal/onboarding"
	"github.com/wil/hrms/internal/storage"
	"github.com/wil/hrms/pkg/middleware"
)

func New(logger *zap.Logger, database *pgxpool.Pool, aesKey []byte) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)

	router := gin.New()

	router.Use(
		middleware.CORS(),
		middleware.Recovery(logger),
		middleware.RequestLogger(logger),
		middleware.ErrorHandler(logger),
		middleware.Auth(aesKey),
	)

	router.GET("/healthz", handlers.Health)
	router.GET("/readyz", handlers.Readiness(database))
	router.GET("/openapi.yaml", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/yaml; charset=utf-8", docs.OpenAPIYAML)
	})
	router.GET("/swagger", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/swagger/")
	})
	router.Any("/swagger/*any", gin.WrapH(swaggerui.New("HRMS Onboarding API", "/openapi.yaml", "/swagger/")))

	uploadDir := os.Getenv("UPLOAD_DIR")
	if uploadDir == "" {
		uploadDir = "./uploads"
	}
	router.Static("/uploads", uploadDir)

	var documentStorage onboarding.DocumentStorage
	var expenseStorage expenses.StorageService

	s3Storage, storageErr := storage.NewS3StorageFromEnv(context.Background())
	if storageErr == nil {
		documentStorage = s3Storage
		expenseStorage = s3Storage
	} else {
		localStorage, localErr := storage.NewLocalStorage(uploadDir, "/api/uploads")
		if localErr != nil {
			logger.Warn("receipt and document storage is disabled", zap.Error(storageErr), zap.NamedError("localError", localErr))
		} else {
			logger.Info("using local disk storage for uploads", zap.String("dir", uploadDir))
			documentStorage = localStorage
			expenseStorage = localStorage
		}
	}

	authHandler := auth.NewHandler(database, aesKey)
	authHandler.RegisterRoutes(router)

	attendanceHandler := attendance.NewHandler(database)
	attendanceHandler.RegisterRoutes(router)

	onboardingHandler := onboarding.NewHandlerWithStorage(database, aesKey, notifications.NewService(database), documentStorage)
	onboardingHandler.RegisterExtraRoutes(router)

	assetRepository := assets.NewRepository(database)
	assetHandler := assets.NewHandler(assets.NewService(assetRepository), onboardingHandler.ScheduleCompletionRecompute)
	assetHandler.RegisterRoutes(router)
	assetHandler.RegisterExtraRoutes(router, database)

	leaveRepo := leave.NewRepository(database)
	leaveHandler := leave.NewHandler(leave.NewService(leaveRepo))
	leaveHandler.RegisterRoutes(router)
	leaveHandler.RegisterExtraRoutes(router, database)

	// Expenses routes
	expenseRepo := expenses.NewRepository(database)
	expenseService := expenses.NewService(expenseRepo, expenseRepo.Owner)
	if expenseStorage != nil {
		expenseService = expenses.NewService(expenseRepo, expenseRepo.Owner, expenseStorage)
	}
	expenseHandler := expenses.NewHandler(expenseService)
	expenseHandler.RegisterRoutes(router)
	expenseHandler.RegisterExtraRoutes(router, database)

	router.GET("/onboarding/profile", onboardingHandler.GetProfile)
	router.PUT("/onboarding/profile/primary", onboardingHandler.UpdatePrimary)
	router.POST("/onboarding/education", onboardingHandler.CreateEducation)
	router.PUT("/onboarding/education/:id", onboardingHandler.UpdateEducation)
	router.DELETE("/onboarding/education/:id", onboardingHandler.DeleteEducation)
	router.POST("/onboarding/experience", onboardingHandler.CreateExperience)
	router.PUT("/onboarding/experience/:id", onboardingHandler.UpdateExperience)
	router.DELETE("/onboarding/experience/:id", onboardingHandler.DeleteExperience)
	router.PUT("/onboarding/profile/contact", onboardingHandler.UpdateContact)
	router.PUT("/onboarding/identity", onboardingHandler.UpdateIdentity)
	router.PUT("/onboarding/addresses", onboardingHandler.UpdateAddresses)
	router.PUT("/onboarding/relations", onboardingHandler.UpdateRelations)
	router.POST("/onboarding/documents/upload", onboardingHandler.UploadDocument)
	router.GET("/onboarding/documents", onboardingHandler.GetDocuments)
	router.DELETE("/onboarding/documents/:id", onboardingHandler.DeleteDocument)
	router.PATCH("/onboarding/documents/:id/verify", onboardingHandler.VerifyDocument)
	router.PUT("/onboarding/documents/:id/re-upload", onboardingHandler.ReuploadDocument)
	router.POST("/onboarding/admin/remind/:employeeId", onboardingHandler.RemindEmployee)
	router.GET("/onboarding/admin/dashboard", onboardingHandler.AdminDashboard)

	router.NoRoute(func(c *gin.Context) {
		_ = c.Error(&middleware.AppError{
			Code:       40401,
			Message:    "Route not found",
			HTTPStatus: http.StatusNotFound,
		})
		c.Abort()
	})

	return router
}
