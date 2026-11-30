package importer

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

// existing membaca data toko yang diperlukan untuk memeriksa berkas.
func existing(ctx context.Context, q db.Querier) (Existing, error) {
	have := Existing{SKUs: map[string]bool{}, Barcodes: map[string]bool{}, Categories: map[string]Master{}, Brands: map[string]Master{}}
	set := func(query string, into map[string]bool) error {
		rows, err := q.Query(ctx, query)
		if err != nil {
			return err
		}
		var value string
		_, err = pgx.ForEachRow(rows, []any{&value}, func() error {
			into[value] = true
			return nil
		})
		return err
	}
	masters := func(query string, into map[string]Master) error {
		rows, err := q.Query(ctx, query)
		if err != nil {
			return err
		}
		var key string
		var m Master
		_, err = pgx.ForEachRow(rows, []any{&key, &m.ID, &m.Active, &m.Class}, func() error {
			into[key] = m
			return nil
		})
		return err
	}
	if err := set(`SELECT lower(sku) FROM products`, have.SKUs); err != nil {
		return have, err
	}
	if err := set(`SELECT barcode FROM product_barcodes`, have.Barcodes); err != nil {
		return have, err
	}
	if err := masters(`SELECT lower(name),id,is_active,regulatory_class FROM categories`, have.Categories); err != nil {
		return have, err
	}
	if err := masters(`SELECT lower(name),id,is_active,'' FROM brands`, have.Brands); err != nil {
		return have, err
	}
	rows, err := q.Query(ctx, `SELECT id,name,symbol,dimension,is_active FROM units`)
	if err != nil {
		return have, err
	}
	have.Units, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Unit])
	return have, err
}

// apply menulis rencana yang sudah bebas kesalahan, seluruhnya dalam tx.
func apply(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, plan Plan, have Existing, filename string) error {
	units := map[string]uuid.UUID{}
	for _, u := range plan.NewUnits {
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO units(id,name,symbol,dimension) VALUES($1,$2,$2,$3)`, id, u.Name, u.Dimension); err != nil {
			return err
		}
		units[strings.ToLower(u.Name)] = id
	}
	newMasters := func(table string, names []string, known map[string]Master, extra string) error {
		for _, name := range names {
			m := Master{ID: uuid.New(), Active: true}
			if _, err := tx.Exec(ctx, `INSERT INTO `+table+`(id,name`+extra, m.ID, name); err != nil {
				return err
			}
			known[strings.ToLower(name)] = m
		}
		return nil
	}
	if err := newMasters("categories", plan.NewCategories, have.Categories, `,regulatory_class) VALUES($1,$2,'GENERAL')`); err != nil {
		return err
	}
	if err := newMasters("brands", plan.NewBrands, have.Brands, `) VALUES($1,$2)`); err != nil {
		return err
	}

	var openings []inventory.OpeningItem
	for _, p := range plan.Products {
		ids := make([]uuid.UUID, len(p.Units))
		for i, u := range p.Units {
			if ids[i] = u.UnitID; ids[i] == uuid.Nil {
				ids[i] = units[strings.ToLower(u.Name)]
			}
		}
		request := catalog.CreateProductRequest{
			SKU: p.SKU, Name: p.Name, CategoryID: have.Categories[strings.ToLower(p.Category)].ID,
			BaseUnitID: ids[0], InventoryMode: "PACKAGED", MinimumBaseQty: p.Minimum,
		}
		if p.Pool {
			request.InventoryMode = "POOL"
		}
		if p.Brand != "" {
			brand := have.Brands[strings.ToLower(p.Brand)].ID
			request.BrandID = &brand
		}
		for i, u := range p.Units {
			request.Units = append(request.Units, catalog.ProductUnitInput{
				UnitID: ids[i], Factor: u.Factor, QuantityStep: u.Step, SellingPriceRp: u.Price,
				IsSellable: u.Price != nil, IsPurchasable: true, Barcodes: u.Barcodes,
			})
			if u.ChildCount > 0 {
				request.PackagingEdges = append(request.PackagingEdges,
					catalog.PackagingEdgeInput{ParentUnitID: ids[i], ChildUnitID: ids[u.Child], ChildCount: u.ChildCount})
			}
		}
		productID, err := catalog.CreateTx(ctx, tx, d, actor, request)
		if err != nil {
			return err
		}
		if !hasStock(p) {
			continue
		}
		rows, err := tx.Query(ctx, `SELECT unit_id,id FROM product_units WHERE product_id=$1`, productID)
		if err != nil {
			return err
		}
		productUnits := map[uuid.UUID]uuid.UUID{}
		var unitID, id uuid.UUID
		if _, err := pgx.ForEachRow(rows, []any{&unitID, &id}, func() error {
			productUnits[unitID] = id
			return nil
		}); err != nil {
			return err
		}
		for i, u := range p.Units {
			if u.Cost != nil {
				openings = append(openings, inventory.OpeningItem{ProductUnitID: productUnits[ids[i]], Quantity: u.Stock,
					AcquisitionCostRp: u.Cost, ExpectedInventoryVersion: 1})
			}
		}
	}
	if len(openings) > 0 {
		reason := "impor " + filename
		if _, err := inventory.PostOpening(ctx, tx, d, actor, inventory.OpeningRequest{Reason: reason, Items: openings}); err != nil {
			return err
		}
	}
	return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "product.import", EntityType: "product",
		After: map[string]any{"file": filename, "products": len(plan.Products), "stock_rows": plan.StockRows,
			"stock_value_rp": num.Money(plan.StockValue)}, Reason: "impor " + filename})
}

func hasStock(p Product) bool {
	for _, u := range p.Units {
		if u.Stock.GreaterThan(decimal.Zero) {
			return true
		}
	}
	return false
}
