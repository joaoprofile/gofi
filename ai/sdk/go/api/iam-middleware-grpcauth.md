# iam/middleware/grpcauth

`import "github.com/joaoprofile/gofi-sdk-go/iam/middleware/grpcauth"` · SDK gofi/v0.3.0 (48dc2c1)

> Gerado do código-fonte do SDK — não edite. Regenere com `gofi update sdk`.

Package grpcauth holds the gRPC auth interceptors. They live apart from
iam/middleware so HTTP-only services never link gRPC. Handlers read the
claims with middleware.ClaimsFromContext, as in HTTP.

## Funções

### grpcauth.AuthInterceptor

```go
func AuthInterceptor(svc *core.IAMService, opts ...GRPCOption) grpc.UnaryServerInterceptor
```

AuthInterceptor is the gRPC equivalent of middleware.AuthMiddleware for unary RPCs.
Validates the token from the "authorization: Bearer" metadata entry.
Injects the claims into the context for use in gRPC handlers.
Only health checks are public unless opts add more (see WithPublicReflection).

### grpcauth.AuthStreamInterceptor

```go
func AuthStreamInterceptor(svc *core.IAMService, opts ...GRPCOption) grpc.StreamServerInterceptor
```

AuthStreamInterceptor is the gRPC equivalent of middleware.AuthMiddleware for streaming RPCs.

## grpcauth.GRPCOption

```go
type GRPCOption func(*grpcOptions)
```

GRPCOption configures the auth interceptors.

### grpcauth.WithPublicMethods

```go
func WithPublicMethods(methods ...string) GRPCOption
```

WithPublicMethods lets methods through without a token. An entry names one
method ("/pkg.Service/Method") or, ending in "/" or ".", everything under it
("/pkg.Service/", "/pkg."). Entries that name no package or service ("", "/")
are ignored: they would open the whole server.

### grpcauth.WithPublicReflection

```go
func WithPublicReflection() GRPCOption
```

WithPublicReflection lets server reflection through without a token. Off by
default: reflection lists every service and method to anyone.

