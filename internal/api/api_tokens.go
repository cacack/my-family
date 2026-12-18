package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/repository"
)

// CodeAPITokenLimit refuses a create by a user who already holds
// auth.MaxAPITokensPerUser API tokens.
const CodeAPITokenLimit = "API_TOKEN_LIMIT" // #nosec G101 -- an error code, not a credential.

// signedInUser is the user making a request to one of their own account's
// operations. authenticate refuses such a request without one before the
// handler runs.
func signedInUser(ctx context.Context) (*repository.User, error) {
	user := userFrom(ctx)
	if user == nil {
		return nil, echo.NewHTTPError(http.StatusUnauthorized, "Sign in to continue")
	}
	return user, nil
}

func apiTokenOf(token *repository.APIToken) APIToken {
	return APIToken{Id: token.ID, Name: token.Name, CreatedAt: token.CreatedAt, LastUsedAt: token.LastUsedAt}
}

func apiTokenListOf(tokens []repository.APIToken) APITokenList {
	items := make([]APIToken, len(tokens))
	for i := range tokens {
		items[i] = apiTokenOf(&tokens[i])
	}
	return APITokenList{Items: items}
}

// ListAPITokens implements StrictServerInterface.
func (ss *StrictServer) ListAPITokens(ctx context.Context, _ ListAPITokensRequestObject) (ListAPITokensResponseObject, error) {
	if ss.server.config.OpenMode() {
		return ListAPITokens409JSONResponse{accountsOnly}, nil
	}
	user, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	tokens, err := ss.server.auth.APITokens(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	return ListAPITokens200JSONResponse(apiTokenListOf(tokens)), nil
}

// CreateAPIToken implements StrictServerInterface.
func (ss *StrictServer) CreateAPIToken(ctx context.Context, request CreateAPITokenRequestObject) (CreateAPITokenResponseObject, error) {
	if ss.server.config.OpenMode() {
		return CreateAPIToken409JSONResponse(authError(CodeConflict, openModeMessage)), nil
	}
	if _, err := signedInUser(ctx); err != nil {
		return nil, err
	}
	created, err := ss.server.auth.CreateAPIToken(ctx, actorFrom(ctx), requestInfoFrom(ctx).sessionToken, request.Body.Name)
	switch {
	case err == nil:
		return CreateAPIToken201JSONResponse{
			Id: created.ID, Name: created.Name, CreatedAt: created.CreatedAt, Token: created.Token,
		}, nil
	case errors.Is(err, auth.ErrInvalidInput):
		return CreateAPIToken400JSONResponse{BadRequestJSONResponse(authError(CodeValidation, err.Error()))}, nil
	case errors.Is(err, auth.ErrNoSession):
		return CreateAPIToken401JSONResponse{UnauthenticatedJSONResponse(authError(CodeUnauthenticated, "Sign in to continue"))}, nil
	case errors.Is(err, auth.ErrAPITokenLimit):
		return CreateAPIToken409JSONResponse(authError(CodeAPITokenLimit, fmt.Sprintf(
			"You already have %d API tokens, the most allowed. Revoke one you no longer use first.", auth.MaxAPITokensPerUser))), nil
	default:
		return nil, err
	}
}

// RevokeAPIToken implements StrictServerInterface.
func (ss *StrictServer) RevokeAPIToken(ctx context.Context, request RevokeAPITokenRequestObject) (RevokeAPITokenResponseObject, error) {
	if ss.server.config.OpenMode() {
		return RevokeAPIToken409JSONResponse{accountsOnly}, nil
	}
	user, err := signedInUser(ctx)
	if err != nil {
		return nil, err
	}
	err = ss.server.auth.RevokeAPIToken(ctx, actorFrom(ctx), user.ID, request.TokenId)
	switch {
	case err == nil:
		return RevokeAPIToken204Response{}, nil
	case errors.Is(err, auth.ErrAPITokenNotFound):
		return RevokeAPIToken404JSONResponse{NotFoundJSONResponse(authError(CodeNotFound, "You have no such API token"))}, nil
	default:
		return nil, err
	}
}

// ListUserAPITokens implements StrictServerInterface.
func (ss *StrictServer) ListUserAPITokens(ctx context.Context, request ListUserAPITokensRequestObject) (ListUserAPITokensResponseObject, error) {
	if ss.server.config.OpenMode() {
		return ListUserAPITokens409JSONResponse{accountsOnly}, nil
	}
	tokens, err := ss.server.auth.MemberAPITokens(ctx, request.Id)
	switch {
	case err == nil:
		return ListUserAPITokens200JSONResponse(apiTokenListOf(tokens)), nil
	case errors.Is(err, auth.ErrUserNotFound):
		return ListUserAPITokens404JSONResponse{NotFoundJSONResponse(authError(CodeNotFound, "User not found"))}, nil
	default:
		return nil, err
	}
}

// RevokeUserAPIToken implements StrictServerInterface.
func (ss *StrictServer) RevokeUserAPIToken(ctx context.Context, request RevokeUserAPITokenRequestObject) (RevokeUserAPITokenResponseObject, error) {
	if ss.server.config.OpenMode() {
		return RevokeUserAPIToken409JSONResponse{accountsOnly}, nil
	}
	err := ss.server.auth.RevokeAPIToken(ctx, actorFrom(ctx), request.Id, request.TokenId)
	switch {
	case err == nil:
		return RevokeUserAPIToken204Response{}, nil
	case errors.Is(err, auth.ErrAPITokenNotFound):
		return RevokeUserAPIToken404JSONResponse{NotFoundJSONResponse(authError(CodeNotFound, "The user has no such API token"))}, nil
	default:
		return nil, err
	}
}
