package faire

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// BrandsService provides operations on the brand associated with the current credentials.
type BrandsService struct {
	client *Client
}

// Profile retrieves the current brand's profile.
func (s *BrandsService) Profile(ctx context.Context) (*BrandProfile, error) {
	var profile BrandProfile
	if err := s.client.doJSON(ctx, http.MethodGet, "/brands/profile", nil, nil, &profile); err != nil {
		return nil, err
	}
	return &profile, nil
}

// OrdersService provides operations for listing and fulfilling Faire brand orders.
type OrdersService struct {
	client  *Client
	capture func([]byte)
}

// WithRawResponses returns a copy of the service that passes each decoded List or Get response's
// original JSON body to capture, synchronously. The callback may retain the bytes and must be safe
// for concurrent use if the returned service is used concurrently.
func (s OrdersService) WithRawResponses(capture func([]byte)) *OrdersService {
	s.capture = capture
	return &s
}

// List retrieves one filtered, cursor-paginated page of orders and delivers its raw body if capture is configured.
func (s *OrdersService) List(ctx context.Context, options *OrderListOptions) (*OrderPage, error) {
	query := orderListQuery(options)
	var page OrderPage
	if err := s.client.doJSONCapturing(ctx, http.MethodGet, "/orders", query, nil, &page, s.capture); err != nil {
		return nil, err
	}
	return &page, nil
}

// Get retrieves an order by its Faire ID and delivers its raw body if capture is configured.
func (s *OrdersService) Get(ctx context.Context, orderID OrderID) (*Order, error) {
	var order Order
	if err := s.client.doJSONCapturing(ctx, http.MethodGet, orderPath(orderID), nil, nil, &order, s.capture); err != nil {
		return nil, err
	}
	return &order, nil
}

// Cancel cancels an order using the supplied cancellation reason and optional note.
func (s *OrdersService) Cancel(ctx context.Context, orderID OrderID, request CancelOrderRequest) (*Order, error) {
	var order Order
	if err := s.client.doJSON(ctx, http.MethodPut, orderPath(orderID)+"/cancel", nil, request, &order); err != nil {
		return nil, err
	}
	return &order, nil
}

// UpdateItemsAvailability updates the availability status of variants in an order.
func (s *OrdersService) UpdateItemsAvailability(ctx context.Context, orderID OrderID, request UpdateOrderItemsAvailabilityRequest) (*Order, error) {
	var order Order
	if err := s.client.doJSON(ctx, http.MethodPost, orderPath(orderID)+"/items/availability", nil, request, &order); err != nil {
		return nil, err
	}
	return &order, nil
}

// DownloadPackingSlipPDF retrieves an order packing-slip PDF using Faire's default timezone and reports close failures.
// ctx scopes the request, orderID identifies the brand order, and it returns raw PDF bytes or an API error.
func (s *OrdersService) DownloadPackingSlipPDF(ctx context.Context, orderID OrderID) (pdf []byte, err error) {
	response, err := s.client.doWithAccept(ctx, http.MethodGet, orderPath(orderID)+"/packing-slip-pdf", nil, nil, "application/pdf")
	if err != nil {
		return nil, err
	}
	defer func() {
		// Preserve a read error because it explains why the returned PDF is incomplete.
		if closeErr := response.Body.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("faire: close packing slip PDF response: %w", closeErr)
		}
	}()

	pdf, err = io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("faire: read packing slip PDF: %w", err)
	}
	return pdf, nil
}

// MoveToProcessing moves a new order into the processing state.
func (s *OrdersService) MoveToProcessing(ctx context.Context, orderID OrderID, request MoveOrderToProcessingRequest) (*Order, error) {
	var order Order
	if err := s.client.doJSON(ctx, http.MethodPut, orderPath(orderID)+"/processing", nil, request, &order); err != nil {
		return nil, err
	}
	return &order, nil
}

// AddShipments adds shipment and tracking information to an order.
func (s *OrdersService) AddShipments(ctx context.Context, orderID OrderID, request AddShipmentsRequest) (*Order, error) {
	var order Order
	if err := s.client.doJSON(ctx, http.MethodPost, orderPath(orderID)+"/shipments", nil, request, &order); err != nil {
		return nil, err
	}
	return &order, nil
}

// orderListQuery translates optional order-list controls into Faire query parameters.
func orderListQuery(options *OrderListOptions) url.Values {
	if options == nil {
		return nil
	}
	query := url.Values{}
	setInt64(query, "limit", options.Limit)
	setInt64(query, "page", options.Page)
	setString(query, "updated_at_min", options.UpdatedAtMin)
	if len(options.ExcludedStates) > 0 {
		states := make([]string, len(options.ExcludedStates))
		for index, state := range options.ExcludedStates {
			states[index] = string(state)
		}
		query.Set("excluded_states", strings.Join(states, ","))
	}
	setString(query, "ship_after_max", options.ShipAfterMax)
	setString(query, "created_at_min", options.CreatedAtMin)
	if options.SortBy != nil {
		query.Set("sort_by", string(*options.SortBy))
	}
	setString(query, "cursor", options.Cursor)
	if options.OriginalOrderID != nil {
		query.Set("original_order_id", string(*options.OriginalOrderID))
	}
	return query
}

// orderPath returns the escaped API path for an order.
func orderPath(orderID OrderID) string {
	return "/orders/" + url.PathEscape(string(orderID))
}

// setInt64 adds a query parameter when value is present.
func setInt64(query url.Values, name string, value *int64) {
	if value != nil {
		query.Set(name, strconv.FormatInt(*value, 10))
	}
}

// setString adds a query parameter when value is present.
func setString(query url.Values, name string, value *string) {
	if value != nil {
		query.Set(name, *value)
	}
}
