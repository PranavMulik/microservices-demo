// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	pb "github.com/GoogleCloudPlatform/microservices-demo/src/checkoutservice/genproto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type emptyCartTestServices struct {
	pb.UnimplementedCartServiceServer
	pb.UnimplementedProductCatalogServiceServer
	pb.UnimplementedCurrencyServiceServer
	pb.UnimplementedShippingServiceServer
	pb.UnimplementedPaymentServiceServer
	pb.UnimplementedEmailServiceServer

	catalogCalls  atomic.Int32
	currencyCalls atomic.Int32
	shippingCalls atomic.Int32
	paymentCalls  atomic.Int32
	emailCalls    atomic.Int32
}

func (*emptyCartTestServices) GetCart(context.Context, *pb.GetCartRequest) (*pb.Cart, error) {
	return &pb.Cart{}, nil
}

func (s *emptyCartTestServices) ListProducts(context.Context, *pb.Empty) (*pb.ListProductsResponse, error) {
	s.catalogCalls.Add(1)
	return &pb.ListProductsResponse{}, nil
}

func (s *emptyCartTestServices) GetProduct(context.Context, *pb.GetProductRequest) (*pb.Product, error) {
	s.catalogCalls.Add(1)
	return &pb.Product{PriceUsd: &pb.Money{CurrencyCode: "USD"}}, nil
}

func (s *emptyCartTestServices) SearchProducts(context.Context, *pb.SearchProductsRequest) (*pb.SearchProductsResponse, error) {
	s.catalogCalls.Add(1)
	return &pb.SearchProductsResponse{}, nil
}

func (s *emptyCartTestServices) GetSupportedCurrencies(context.Context, *pb.Empty) (*pb.GetSupportedCurrenciesResponse, error) {
	s.currencyCalls.Add(1)
	return &pb.GetSupportedCurrenciesResponse{}, nil
}

func (s *emptyCartTestServices) Convert(_ context.Context, req *pb.CurrencyConversionRequest) (*pb.Money, error) {
	s.currencyCalls.Add(1)
	return &pb.Money{CurrencyCode: req.ToCode}, nil
}

func (s *emptyCartTestServices) GetQuote(context.Context, *pb.GetQuoteRequest) (*pb.GetQuoteResponse, error) {
	s.shippingCalls.Add(1)
	return &pb.GetQuoteResponse{CostUsd: &pb.Money{CurrencyCode: "USD"}}, nil
}

func (s *emptyCartTestServices) ShipOrder(context.Context, *pb.ShipOrderRequest) (*pb.ShipOrderResponse, error) {
	s.shippingCalls.Add(1)
	return &pb.ShipOrderResponse{}, nil
}

func (s *emptyCartTestServices) Charge(context.Context, *pb.ChargeRequest) (*pb.ChargeResponse, error) {
	s.paymentCalls.Add(1)
	return &pb.ChargeResponse{}, nil
}

func (s *emptyCartTestServices) SendOrderConfirmation(context.Context, *pb.SendOrderConfirmationRequest) (*pb.Empty, error) {
	s.emailCalls.Add(1)
	return &pb.Empty{}, nil
}

func TestHasCartItems(t *testing.T) {
	tests := []struct {
		name  string
		items []*pb.CartItem
		want  bool
	}{
		{name: "nil cart", want: false},
		{name: "empty cart", items: []*pb.CartItem{}, want: false},
		{name: "zero quantity items", items: []*pb.CartItem{{Quantity: 0}}, want: false},
		{name: "cart with positive quantity", items: []*pb.CartItem{{Quantity: 1}}, want: true},
		{name: "positive quantity after zero quantity item", items: []*pb.CartItem{{Quantity: 0}, {Quantity: 2}}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasCartItems(tt.items); got != tt.want {
				t.Errorf("hasCartItems(%v) = %t, want %t", tt.items, got, tt.want)
			}
		})
	}
}

func TestPlaceOrderEmptyCartReturnsFailedPreconditionWithoutDownstreamCalls(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := grpc.NewServer()
	services := &emptyCartTestServices{}
	pb.RegisterCartServiceServer(server, services)
	pb.RegisterProductCatalogServiceServer(server, services)
	pb.RegisterCurrencyServiceServer(server, services)
	pb.RegisterShippingServiceServer(server, services)
	pb.RegisterPaymentServiceServer(server, services)
	pb.RegisterEmailServiceServer(server, services)
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	service := &checkoutService{
		cartSvcConn:          conn,
		productCatalogSvcConn: conn,
		currencySvcConn:       conn,
		shippingSvcConn:       conn,
		paymentSvcConn:        conn,
		emailSvcConn:          conn,
	}
	_, err = service.PlaceOrder(context.Background(), &pb.PlaceOrderRequest{
		UserId:       "test-user",
		UserCurrency: "USD",
	})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("PlaceOrder error code = %s, want %s (error: %v)", status.Code(err), codes.FailedPrecondition, err)
	}
	if got := status.Convert(err).Message(); got != emptyCartMessage {
		t.Errorf("PlaceOrder error message = %q, want %q", got, emptyCartMessage)
	}

	if got := services.catalogCalls.Load(); got != 0 {
		t.Errorf("catalog calls = %d, want 0", got)
	}
	if got := services.currencyCalls.Load(); got != 0 {
		t.Errorf("currency calls = %d, want 0", got)
	}
	if got := services.shippingCalls.Load(); got != 0 {
		t.Errorf("shipping calls = %d, want 0", got)
	}
	if got := services.paymentCalls.Load(); got != 0 {
		t.Errorf("payment calls = %d, want 0", got)
	}
	if got := services.emailCalls.Load(); got != 0 {
		t.Errorf("email calls = %d, want 0", got)
	}
}
