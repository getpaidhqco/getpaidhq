package handler

import (
	"github.com/go-fuego/fuego"
	"github.com/go-fuego/fuego/option"

	"getpaidhq/internal/core/port"
	"getpaidhq/internal/core/service"
)

// PaymentMethodHandler exposes the flat /payment-methods/{id} GET endpoint.
type PaymentMethodHandler struct {
	customerService *service.CustomerService
	authz           port.Authz
}

func NewPaymentMethodHandler(customerService *service.CustomerService, authz port.Authz) *PaymentMethodHandler {
	return &PaymentMethodHandler{customerService: customerService, authz: authz}
}

func (s *PaymentMethodHandler) RegisterRoutes(srv *fuego.Server) {
	g := fuego.Group(srv, "/payment-methods", option.Tags("Payment Methods"))
	fuego.Get(g, "/{id}", s.Get, option.Summary("Get a payment method"), option.OperationID("getPaymentMethod"))
}

func (s *PaymentMethodHandler) Get(c fuego.ContextNoBody) (PaymentMethodResponse, error) {
	if err := enforce(c, s.authz, port.ActionGetPaymentMethod); err != nil {
		return PaymentMethodResponse{}, err
	}
	authUser := AuthUserFrom(c)
	pm, err := s.customerService.GetPaymentMethod(c.Context(), authUser.OrgId, c.PathParam("id"))
	if err != nil {
		return PaymentMethodResponse{}, NewApiErrorFromError(err)
	}
	return NewPaymentMethodResponse(pm), nil
}
