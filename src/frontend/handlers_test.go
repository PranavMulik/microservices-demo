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
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	pb "github.com/GoogleCloudPlatform/microservices-demo/src/frontend/genproto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type testCartService struct {
	pb.UnimplementedCartServiceServer
}

func (testCartService) GetCart(context.Context, *pb.GetCartRequest) (*pb.Cart, error) {
	return &pb.Cart{Items: []*pb.CartItem{{ProductId: "test-product", Quantity: 1}}}, nil
}

type testCheckoutService struct {
	pb.UnimplementedCheckoutServiceServer
	code codes.Code
}

func (s testCheckoutService) PlaceOrder(context.Context, *pb.PlaceOrderRequest) (*pb.PlaceOrderResponse, error) {
	return nil, status.Error(s.code, "test checkout failure")
}

func TestIsCartEmpty(t *testing.T) {
	tests := []struct {
		name string
		cart []*pb.CartItem
		want bool
	}{
		{name: "nil cart", want: true},
		{name: "empty cart", cart: []*pb.CartItem{}, want: true},
		{name: "zero quantity items", cart: []*pb.CartItem{{Quantity: 0}}, want: true},
		{name: "cart with positive quantity", cart: []*pb.CartItem{{Quantity: 1}}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isCartEmpty(tt.cart); got != tt.want {
				t.Errorf("isCartEmpty(%v) = %t, want %t", tt.cart, got, tt.want)
			}
		})
	}
}

func TestPlaceOrderHandlerMapsCheckoutErrors(t *testing.T) {
	tests := []struct {
		name       string
		code       codes.Code
		wantStatus int
		wantBody   string
	}{
		{
			name:       "failed precondition",
			code:       codes.FailedPrecondition,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   emptyCartMessage,
		},
		{
			name:       "other grpc error",
			code:       codes.Internal,
			wantStatus: http.StatusInternalServerError,
			wantBody:   "failed to complete the order",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer()
			pb.RegisterCartServiceServer(server, testCartService{})
			pb.RegisterCheckoutServiceServer(server, testCheckoutService{code: tt.code})
			go func() {
				_ = server.Serve(listener)
			}()
			t.Cleanup(server.Stop)

			conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			form := url.Values{
				"email":                         {"shopper@example.com"},
				"street_address":                {"123 Main Street"},
				"zip_code":                      {"94043"},
				"city":                          {"Mountain View"},
				"state":                         {"CA"},
				"country":                       {"United States"},
				"credit_card_number":            {"5272940000751666"},
				"credit_card_expiration_month":  {"12"},
				"credit_card_expiration_year":   {"2030"},
				"credit_card_cvv":               {"123"},
			}
			req := httptest.NewRequest(http.MethodPost, "/cart/checkout", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			ctx := context.WithValue(req.Context(), ctxKeyLog{}, logrus.New())
			ctx = context.WithValue(ctx, ctxKeySessionID{}, "test-session")
			req = req.WithContext(ctx)

			recorder := httptest.NewRecorder()
			(&frontendServer{cartSvcConn: conn, checkoutSvcConn: conn}).placeOrderHandler(recorder, req)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d; body: %s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), tt.wantBody) {
				t.Errorf("response body %q does not contain %q", recorder.Body.String(), tt.wantBody)
			}
		})
	}
}
