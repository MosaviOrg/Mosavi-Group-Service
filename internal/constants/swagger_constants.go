package constants

// ========== Swagger API Info ==========
const (
	// Basic API information
	SwaggerTitle          = "Mosavi Group Service API"
	SwaggerDescription    = "Mosavi group service API documentation"
	SwaggerVersion        = "1.0"
	SwaggerTermsOfService = "http://swagger.io/terms/"

	// Contact information
	SwaggerContactName  = "API Support"
	SwaggerContactEmail = "dev@example.com"

	// License information
	SwaggerLicenseName = "AGPL-3.0"
	SwaggerLicenseURL  = "https://www.gnu.org/licenses/agpl-3.0.html"

	// Swagger paths
	SwaggerBasePath    = "/"
	SwaggerUIPath      = "/groups/swagger/*any"
	SwaggerDocJSONPath = "/groups/swagger/doc.json"
	SwaggerDocYAMLPath = "/groups/swagger/doc.yaml"
	SwaggerIndexPath   = "/groups/swagger/index.html"
)

// ========== Swagger Schemes ==========
var (
	SwaggerSchemes = []string{"http", "https"}
)

// ========== Swagger Tags ==========
const (
	SwaggerTagGroup = "Group"
	SwaggerTagUser  = "User"
	SwaggerTagAuth  = "Auth"
)

// ========== Swagger Content Types ==========
const (
	SwaggerAcceptJSON  = "json"
	SwaggerProduceJSON = "json"
)

// ========== Swagger Response Messages ==========
const (
	// Success messages
	SwaggerSuccessCreate = "Created successfully"
	SwaggerSuccessUpdate = "Updated successfully"
	SwaggerSuccessDelete = "Deleted successfully"
	SwaggerSuccessGet    = "Retrieved successfully"

	// Error messages
	SwaggerErrorParams    = "Invalid request parameters"
	SwaggerErrorServer    = "Internal server error"
	SwaggerErrorNotFound  = "Resource not found"
	SwaggerErrorAuth      = "Authentication failed"
	SwaggerErrorForbidden = "Insufficient permissions"
)

// ========== Swagger API Summaries ==========
const (
	// Group APIs
	SwaggerSummaryCreateGroup = "Create group"
	SwaggerSummaryGetGroup    = "Get group details"
	SwaggerSummaryUpdateGroup = "Update group"
	SwaggerSummaryDeleteGroup = "Delete group"
	SwaggerSummaryListGroups  = "Get group list"
)

// ========== Swagger API Descriptions ==========
const (
	// Group APIs
	SwaggerDescCreateGroup = "Create a new group"
	SwaggerDescGetGroup    = "Get group details by group ID"
	SwaggerDescUpdateGroup = "Update group information"
	SwaggerDescDeleteGroup = "Delete the specified group"
	SwaggerDescListGroups  = "Get the list of all groups"
)

// ========== Swagger Parameter Names ==========
const (
	SwaggerParamData          = "data"
	SwaggerParamID            = "id"
	SwaggerParamPage          = "page"
	SwaggerParamSize          = "size"
	SwaggerParamAuthorization = "Authorization"
)

// ========== Swagger Parameter Descriptions ==========
const (
	SwaggerParamDescCreateGroup = "Create group parameters"
	SwaggerParamDescUpdateGroup = "Update group parameters"
	SwaggerParamDescID          = "Group ID"
	SwaggerParamDescPage        = "Page number"
	SwaggerParamDescSize        = "Items per page"
	SwaggerParamDescAuth        = "Authentication token"
)
