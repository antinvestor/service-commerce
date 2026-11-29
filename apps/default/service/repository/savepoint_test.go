// Copyright 2023-2026 Ant Investor Ltd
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

package repository_test

import (
	"testing"

	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
)

// A statement that fails inside a nested transaction (a savepoint) must leave
// the outer transaction usable: the savepoint rolls back, later statements
// run under the same tenancy binding and the outer transaction commits.
func (rts *RepositoryTestSuite) TestNestedTransactionFailureRecovers() {
	t := rts.T()

	rts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := rts.CreateService(t, dep)
		shopRepo, _, _, _, _, _, _, _, _ := rts.getRepos(ctx, svc)
		shop := rts.createTestShop(ctx, shopRepo)
		db := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName).DB(ctx, false)

		err := db.Transaction(func(tx *gorm.DB) error {
			require.NoError(t, tx.Create(&models.OrderSequence{ShopID: shop.GetID(), LastNumber: 5}).Error)

			dupErr := tx.Transaction(func(sp *gorm.DB) error {
				return sp.Create(&models.OrderSequence{ShopID: shop.GetID(), LastNumber: 1}).Error
			})
			require.Error(t, dupErr, "a second sequence row for the shop violates the unique index")

			return tx.Model(&models.OrderSequence{}).
				Where("shop_id = ?", shop.GetID()).
				UpdateColumn("last_number", gorm.Expr("last_number + 1")).Error
		})
		require.NoError(t, err, "the outer transaction survives the failed savepoint")

		seq := &models.OrderSequence{}
		require.NoError(t, db.Where("shop_id = ?", shop.GetID()).First(seq).Error)
		require.Equal(t, int64(6), seq.LastNumber, "work before and after the failed savepoint is committed")
	})
}
