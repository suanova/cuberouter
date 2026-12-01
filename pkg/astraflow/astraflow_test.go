/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

package astraflow

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSign(t *testing.T) {
	params := map[string]string{
		"Action":    "GetUFSquareModelPrices",
		"Limit":     "100",
		"Offset":    "0",
		"PublicKey": "pub",
	}
	require.Equal(t, "f40350e8ffc8e7ef708a6bce044fa774288c4adb", Sign(params, "secret"))
}

func TestFetchAllModelPricesPaginatesAndParsesPrices(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		requests++

		form := map[string]string{}
		for key := range r.PostForm {
			form[key] = r.PostForm.Get(key)
		}
		assert.Equal(t, "GetUFSquareModelPrices", form["Action"])
		assert.Equal(t, "pub", form["PublicKey"])
		assert.Equal(t, "100", form["Limit"])
		signature := form["Signature"]
		require.NotEmpty(t, signature)
		delete(form, "Signature")
		assert.Equal(t, Sign(form, "secret"), signature, "request must carry a valid UCloud signature")

		w.Header().Set("Content-Type", "application/json")
		switch form["Offset"] {
		case "0":
			fmt.Fprint(w, `{"RetCode":0,"TotalCount":3,"Models":[
				{"ModelName":"model-a","Manufacturer":"acme","Tiers":[{"Condition":"base","Rates":[{"ChargeItem":"input","Price":"2.5","Unit":"token"}]}]},
				{"ModelName":"model-b","Tiers":[{"Condition":"base","Rates":[{"ChargeItem":"output","Price":3,"Unit":"token"}]}]}
			]}`)
		case "100":
			fmt.Fprint(w, `{"RetCode":0,"TotalCount":3,"Models":[
				{"ModelName":"model-c","Tiers":[]}
			]}`)
		default:
			t.Fatalf("unexpected offset %q", form["Offset"])
		}
	}))
	defer server.Close()

	client := NewClientWithBaseURL(server.URL, Credential{PublicKey: "pub", PrivateKey: "secret"})
	models, err := client.FetchAllModelPrices(context.Background())
	require.NoError(t, err)
	require.Len(t, models, 3)
	assert.Equal(t, "model-a", models[0].ModelName)
	assert.Equal(t, "acme", models[0].Manufacturer)
	require.Len(t, models[0].Tiers, 1)
	require.Len(t, models[0].Tiers[0].Rates, 1)
	assert.Equal(t, float64(2.5), float64(models[0].Tiers[0].Rates[0].Price))
	assert.Equal(t, float64(3), float64(models[1].Tiers[0].Rates[0].Price))
	assert.Equal(t, "model-c", models[2].ModelName)
	assert.Equal(t, 2, requests)
}

func TestCallReturnsErrorOnNonZeroRetCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"RetCode":1,"Message":"bad key"}`)
	}))
	defer server.Close()

	client := NewClientWithBaseURL(server.URL, Credential{PublicKey: "pub", PrivateKey: "secret"})
	_, err := client.FetchAllModelPrices(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad key")
}
