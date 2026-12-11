package handler

import (
	"getpaidhq/internal/lib/errors"
	"net/http"
	"time"

	"github.com/go-fuego/fuego"
	"github.com/go-fuego/fuego/option"

	"getpaidhq/internal/core/domain"
	"getpaidhq/internal/core/port"
	"getpaidhq/internal/core/service"
)

// OrderHandler handles HTTP requests for orders.
type OrderHandler struct {
	service *service.OrderService
	logger  port.Logger
	authz   port.Authz
	idem    func(http.Handler) http.Handler
}

func NewOrderHandler(orderService *service.OrderService, logger port.Logger, authz port.Authz, idem func(http.Handler) http.Handler) *OrderHandler {
	return &OrderHandler{
		service: orderService,
		logger:  logger,
		authz:   authz,
		idem:    idem,
	}
}

func (o *OrderHandler) RegisterRoutes(s *fuego.Server) {
	g := fuego.Group(s, "/orders",
		option.Tags("Orders"),
		option.Middleware(o.idem),
	)
	fuego.Post(g, "", o.CreateOrder, option.Summary("Create an order"), option.OperationID("createOrder"))
	fuego.Post(g, "/{id}/complete", o.CompleteOrder, option.Summary("Complete an order"), option.OperationID("completeOrder"))
	fuego.Post(g, "/{id}/pay", o.Pay, option.Summary("Initialise an order's payment session"), option.OperationID("payOrder"))
	fuego.Get(g, "/{id}", o.Get, option.Summary("Get an order"), option.OperationID("getOrder"))
	fuego.Get(g, "", o.List, append(PaginationParams(), option.Summary("List orders"), option.OperationID("listOrders"))...)
	fuego.Get(g, "/{id}/subscriptions", o.ListSubscriptions, option.Summary("List subscriptions for an order"), option.OperationID("listOrderSubscriptions"))
}

type CreateOrderResponse struct {
	Order OrderResponse `json:"order"`
	// Invoice is the order's combined open invoice, present only when the order
	// was created with upfront_invoice; omitted otherwise.
	Invoice *CreateOrderInvoice `json:"invoice,omitempty"`
}

// CreateOrderInvoice is the minimal invoice shape returned when an upfront
// invoice was raised for the order.
type CreateOrderInvoice struct {
	Id  string `json:"id"`
	Url string `json:"url"`
}

func (o *OrderHandler) CreateOrder(c fuego.ContextWithBody[CreateOrderRequest]) (CreateOrderResponse, error) {
	authUser := AuthUserFrom(c)
	if !o.authz.Enforce(authUser, port.ActionCreateOrder, "") {
		return CreateOrderResponse{}, NewApiError(errors.ForbiddenError, "You are not allowed to perform this action", nil)
	}

	input, err := c.Body()
	if err != nil {
		return CreateOrderResponse{}, err
	}

	if input.SessionId == "" && len(input.Cart.Items) == 0 {
		return CreateOrderResponse{}, NewApiError(errors.ValidationError, "You must specify cart or session_id", nil)
	}
	if len(input.Cart.Items) > 0 && input.Cart.Currency == "" {
		return CreateOrderResponse{}, NewApiError(errors.ValidationError, "Currency is required", nil)
	}

	rsp, err := o.service.CreateOrder(c.Context(), port.CreateOrderInput{
		OrgId:    authUser.OrgId,
		Currency: input.Cart.Currency,
		Customer: port.CreateOrderInputCustomer{
			Id:        input.Customer.ID,
			Email:     input.Customer.Email,
			FirstName: input.Customer.FirstName,
			LastName:  input.Customer.LastName,
			Phone:     input.Customer.Phone,
			Metadata:  nil,
		},
		SessionId:       input.SessionId,
		PaymentMethodId: input.PaymentMethodId,
		CartItems:       ToCartItems(input.Cart.Items),
		PspId:           domain.Gateway(input.PspId),
		CouponCode:      input.CouponCode,
		Config:          domain.OrderConfig{UpfrontInvoice: input.UpfrontInvoice},
		Metadata:        nil,
		Options:         input.Options,
	})
	if err != nil {
		return CreateOrderResponse{}, NewApiErrorFromError(err)
	}

	details, err := o.service.GetDetails(c.Context(), authUser.OrgId, rsp.Order.Id)
	if err != nil {
		return CreateOrderResponse{}, NewApiErrorFromError(err)
	}
	resp := CreateOrderResponse{
		Order: NewOrderResponseFromDetails(details),
	}
	if rsp.Invoice != nil {
		// url is a placeholder until the hosted-invoice link is wired.
		resp.Invoice = &CreateOrderInvoice{Id: rsp.Invoice.Id, Url: ""}
	}
	return resp, nil
}

func (o *OrderHandler) CompleteOrder(c fuego.ContextWithBody[CompleteOrderRequest]) (OrderResponse, error) {
	authUser := AuthUserFrom(c)
	id := c.PathParam("id")

	if !o.authz.Enforce(authUser, port.ActionCreateOrder, "") {
		return OrderResponse{}, NewApiError(errors.ForbiddenError, "You are not allowed to perform this action", nil)
	}

	input, err := c.Body()
	if err != nil {
		return OrderResponse{}, err
	}

	var completedAt time.Time
	if input.Payment.CompletedAt != "" {
		parsed, perr := time.Parse(time.RFC3339, input.Payment.CompletedAt)
		if perr != nil {
			return OrderResponse{}, NewApiError(errors.ValidationError, "Invalid completed_at format", nil)
		}
		completedAt = parsed
	}

	order, err := o.service.CompleteOrder(c.Context(), port.CompleteOrderInput{
		OrgId:           authUser.OrgId,
		Id:              id,
		PaymentMethodId: input.PaymentMethodId,
		PaymentMethod: port.CompleteOrderInputPaymentMethod{
			Psp:       input.PaymentMethod.Psp,
			Name:      input.PaymentMethod.Name,
			IsDefault: input.PaymentMethod.IsDefault,
			Details:   input.PaymentMethod.Details,
			BillingAddress: domain.Address{
				FirstName:  input.PaymentMethod.BillingAddress.FirstName,
				LastName:   input.PaymentMethod.BillingAddress.LastName,
				Email:      input.PaymentMethod.BillingAddress.Email,
				Phone:      input.PaymentMethod.BillingAddress.Phone,
				Line1:      input.PaymentMethod.BillingAddress.Line1,
				Line2:      input.PaymentMethod.BillingAddress.Line2,
				City:       input.PaymentMethod.BillingAddress.City,
				State:      input.PaymentMethod.BillingAddress.State,
				PostalCode: input.PaymentMethod.BillingAddress.PostalCode,
				Country:    domain.Country(input.PaymentMethod.BillingAddress.Country),
			},
			Type:     domain.PaymentMethodType(input.PaymentMethod.Type),
			Token:    input.PaymentMethod.Token,
			Metadata: input.PaymentMethod.Metadata,
		},
		Payment: port.CompleteOrderInputPayment{
			PspId:       input.Payment.PspId,
			CompletedAt: completedAt,
			Reference:   input.Payment.Reference,
			Amount:      input.Payment.Amount,
			Currency:    input.Payment.Currency,
			Metadata:    input.Payment.Metadata,
		},
		Metadata: input.Metadata,
	})
	if err != nil {
		return OrderResponse{}, NewApiErrorFromError(err)
	}
	details, err := o.service.GetDetails(c.Context(), authUser.OrgId, order.Id)
	if err != nil {
		return OrderResponse{}, NewApiErrorFromError(err)
	}
	return NewOrderResponseFromDetails(details), nil
}

type PayOrderRequest struct {
	Psp     string         `json:"psp"`
	Options map[string]any `json:"options"`
}

type PayOrderResponse struct {
	Psp any `json:"psp"`
}

func (o *OrderHandler) Pay(c fuego.ContextWithBody[PayOrderRequest]) (PayOrderResponse, error) {
	authUser := AuthUserFrom(c)
	id := c.PathParam("id")
	if !o.authz.Enforce(authUser, port.ActionCreateOrder, "") {
		return PayOrderResponse{}, NewApiError(errors.ForbiddenError, "You are not allowed to perform this action", nil)
	}
	input, err := c.Body()
	if err != nil {
		return PayOrderResponse{}, err
	}
	resp, err := o.service.InitOrderPayment(c.Context(), authUser.OrgId, id, input.Psp, input.Options)
	if err != nil {
		return PayOrderResponse{}, NewApiErrorFromError(err)
	}
	return PayOrderResponse{Psp: resp.PspResponse}, nil
}

func (o *OrderHandler) ListSubscriptions(c fuego.ContextNoBody) ([]SubscriptionResponse, error) {
	authUser := AuthUserFrom(c)
	id := c.PathParam("id")

	if !o.authz.Enforce(authUser, port.ActionListOrderSubscriptions, "") {
		return nil, NewApiError(errors.ForbiddenError, "You are not allowed to perform this action", nil)
	}

	subs, err := o.service.ListOrderSubscriptions(c.Context(), authUser.OrgId, id)
	if err != nil {
		return nil, NewApiErrorFromError(err)
	}

	// Map through the snake_case DTO — returning raw domain.Subscription leaked
	// PascalCase JSON, unlike every other subscription endpoint. All of an
	// order's subscriptions share the order's customer, so fetch it once.
	details, err := o.service.GetDetails(c.Context(), authUser.OrgId, id)
	if err != nil {
		return nil, NewApiErrorFromError(err)
	}
	rsp := make([]SubscriptionResponse, len(subs))
	for i, sub := range subs {
		rsp[i] = NewSubscriptionResponseFromDetails(service.SubscriptionDetails{
			Subscription: sub,
			Customer:     details.Customer,
		})
	}
	return rsp, nil
}

func (o *OrderHandler) List(c fuego.ContextNoBody) (ListResponse, error) {
	if err := enforce(c, o.authz, port.ActionListOrders); err != nil {
		return ListResponse{}, err
	}
	authUser := AuthUserFrom(c)
	pagination := GetPagination(c)

	details, total, err := o.service.ListDetails(c.Context(), authUser.OrgId, pagination)
	if err != nil {
		return ListResponse{}, NewApiErrorFromError(err)
	}
	orderRsp := make([]OrderResponse, 0, len(details))
	for _, d := range details {
		orderRsp = append(orderRsp, NewOrderResponseFromDetails(d))
	}

	return ListResponse{
		Data: orderRsp,
		Meta: Meta{
			Total: total,
			Page:  pagination.Page,
			Limit: pagination.Limit,
		},
	}, nil
}

func (o *OrderHandler) Get(c fuego.ContextNoBody) (OrderResponse, error) {
	if err := enforce(c, o.authz, port.ActionGetOrder); err != nil {
		return OrderResponse{}, err
	}
	authUser := AuthUserFrom(c)
	id := c.PathParam("id")

	details, err := o.service.GetDetails(c.Context(), authUser.OrgId, id)
	if err != nil {
		return OrderResponse{}, NewApiErrorFromError(err)
	}

	return NewOrderResponseFromDetails(details), nil
}
