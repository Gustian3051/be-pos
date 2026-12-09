package seed

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
	"github.com/pos/backend/internal/production"
)

type cafeIngredUnits struct {
	espresso, milk, sugarPalm, ice, vanilla, matcha uuid.UUID
}

func loadCafeIngredUnits(ctx context.Context, tx pgx.Tx) (cafeIngredUnits, error) {
	get := func(sku string) (uuid.UUID, error) {
		var id uuid.UUID
		err := tx.QueryRow(ctx,
			`SELECT pu.id FROM product_units pu JOIN products p ON p.id=pu.product_id
			 WHERE lower(p.sku)=lower($1) AND pu.factor=1 ORDER BY pu.id LIMIT 1`, sku).Scan(&id)
		if err != nil {
			return uuid.Nil, fmt.Errorf("%s: %w", sku, err)
		}
		return id, nil
	}
	var ci cafeIngredUnits
	var err error
	if ci.espresso, err = get("CAFE-ESP"); err != nil {
		return ci, err
	}
	if ci.milk, err = get("CAFE-MILK"); err != nil {
		return ci, err
	}
	if ci.sugarPalm, err = get("CAFE-AREN"); err != nil {
		return ci, err
	}
	if ci.ice, err = get("CAFE-ICE"); err != nil {
		return ci, err
	}
	if ci.vanilla, err = get("CAFE-VNL"); err != nil {
		return ci, err
	}
	if ci.matcha, err = get("CAFE-MTCH"); err != nil {
		return ci, err
	}
	return ci, nil
}

// seedCafe menambahkan produk menu RECIPE, resep, produksi batch, dan 500 penjualan.
func seedCafe(ctx context.Context, tx pgx.Tx, clk clock.Clock, actor auth.Actor, pool *pgxpool.Pool) error {
	d := httpx.Deps{Pool: pool, Clock: clk}

	// ── 1. Temukan unit "gelas" dan kategori "Minuman Kafe" ───────────────────
	var gelasUnitID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT id FROM units WHERE lower(symbol)='gelas' OR lower(name)='gelas' ORDER BY id LIMIT 1`).
		Scan(&gelasUnitID); err != nil {
		return fmt.Errorf("unit gelas tidak ditemukan: %w", err)
	}
	var cafeCatID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT id FROM categories WHERE lower(name)='minuman kafe' ORDER BY id LIMIT 1`).
		Scan(&cafeCatID); err != nil {
		return fmt.Errorf("kategori Minuman Kafe tidak ditemukan: %w", err)
	}

	// ── 2. Buat produk RECIPE (menu kafe) ─────────────────────────────────────
	type menuSpec struct {
		sku, name string
		priceRp   int64
	}
	menuSpecs := []menuSpec{
		{"CAFE-KOPISU", "Kopi Susu Gula Aren", 28000},
		{"CAFE-AMRCN", "Americano Panas", 22000},
		{"CAFE-MTCHLAT", "Matcha Latte", 32000},
		{"CAFE-SUSMRN", "Susu Murni Dingin", 20000},
	}
	type menuRow struct {
		productID    uuid.UUID
		unitID       uuid.UUID
		priceRp      num.Money
		priceVersion int64
	}
	menus := make([]menuRow, len(menuSpecs))
	for i, ms := range menuSpecs {
		var pid uuid.UUID
		err := tx.QueryRow(ctx,
			`SELECT id FROM products WHERE lower(sku)=lower($1)`, ms.sku).Scan(&pid)
		if err == pgx.ErrNoRows {
			prp := num.Money(ms.priceRp)
			pid, err = catalog.CreateTx(ctx, tx, d, actor, catalog.CreateProductRequest{
				SKU:           ms.sku,
				Name:          ms.name,
				CategoryID:    cafeCatID,
				BaseUnitID:    gelasUnitID,
				InventoryMode: "RECIPE",
				Units: []catalog.ProductUnitInput{{
					UnitID:         gelasUnitID,
					Factor:         num.QtyFromInt(1),
					QuantityStep:   num.QtyFromInt(1),
					SellingPriceRp: &prp,
					IsSellable:     true,
					IsPurchasable:  false,
				}},
			})
		}
		if err != nil {
			return fmt.Errorf("produk RECIPE %s: %w", ms.sku, err)
		}
		var uid uuid.UUID
		var prp num.Money
		var pver int64
		if err := tx.QueryRow(ctx,
			`SELECT id, COALESCE(selling_price_rp,0), price_version
			 FROM product_units WHERE product_id=$1 AND factor=1 ORDER BY id LIMIT 1`, pid).
			Scan(&uid, &prp, &pver); err != nil {
			return fmt.Errorf("unit RECIPE %s: %w", ms.sku, err)
		}
		menus[i] = menuRow{pid, uid, prp, pver}
	}

	// ── 3. Muat ID unit bahan baku ────────────────────────────────────────────
	ci, err := loadCafeIngredUnits(ctx, tx)
	if err != nil {
		return fmt.Errorf("unit bahan: %w", err)
	}

	// ── 4. Pasang resep ke produk RECIPE ──────────────────────────────────────
	pq := func(s string) num.Qty {
		q, e := num.ParseQty(s)
		if e != nil {
			panic("parseQty: " + s)
		}
		return q
	}
	type recipeDef struct {
		idx   int
		lines []catalog.RecipeLineInput
	}
	recipeDefs := []recipeDef{
		{0, []catalog.RecipeLineInput{ // CAFE-KOPISU
			{IngredientProductUnitID: ci.espresso, QtyPerBaseUnit: pq("18")},
			{IngredientProductUnitID: ci.milk, QtyPerBaseUnit: pq("150")},
			{IngredientProductUnitID: ci.sugarPalm, QtyPerBaseUnit: pq("20")},
		}},
		{1, []catalog.RecipeLineInput{ // CAFE-AMRCN
			{IngredientProductUnitID: ci.espresso, QtyPerBaseUnit: pq("25")},
		}},
		{2, []catalog.RecipeLineInput{ // CAFE-MTCHLAT
			{IngredientProductUnitID: ci.matcha, QtyPerBaseUnit: pq("5")},
			{IngredientProductUnitID: ci.milk, QtyPerBaseUnit: pq("180")},
			{IngredientProductUnitID: ci.sugarPalm, QtyPerBaseUnit: pq("15")},
		}},
		{3, []catalog.RecipeLineInput{ // CAFE-SUSMRN
			{IngredientProductUnitID: ci.milk, QtyPerBaseUnit: pq("200")},
			{IngredientProductUnitID: ci.ice, QtyPerBaseUnit: pq("50")},
			{IngredientProductUnitID: ci.vanilla, QtyPerBaseUnit: pq("10")},
		}},
	}
	for _, rd := range recipeDefs {
		m := menus[rd.idx]
		existing, err := catalog.LoadRecipe(ctx, tx, m.productID)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			continue
		}
		if err := catalog.SaveRecipe(ctx, tx, m.productID, rd.lines); err != nil {
			return fmt.Errorf("resep %s: %w", menuSpecs[rd.idx].sku, err)
		}
	}

	// ── 5. Pasang resep ke CAFE-KSB (produk batch POOL) ──────────────────────
	var ksbProductID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT id FROM products WHERE lower(sku)=lower('CAFE-KSB')`).Scan(&ksbProductID); err != nil {
		return fmt.Errorf("CAFE-KSB product: %w", err)
	}
	ksbExisting, err := catalog.LoadRecipe(ctx, tx, ksbProductID)
	if err != nil {
		return err
	}
	if len(ksbExisting) == 0 {
		if err := catalog.SaveRecipe(ctx, tx, ksbProductID, []catalog.RecipeLineInput{
			{IngredientProductUnitID: ci.espresso, QtyPerBaseUnit: pq("18")},
			{IngredientProductUnitID: ci.milk, QtyPerBaseUnit: pq("150")},
			{IngredientProductUnitID: ci.sugarPalm, QtyPerBaseUnit: pq("20")},
		}); err != nil {
			return fmt.Errorf("resep CAFE-KSB: %w", err)
		}
	}

	// ── 6. Produksi batch CAFE-KSB (20 × 50 gelas) ───────────────────────────
	var ksbUnitID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT pu.id FROM product_units pu JOIN products p ON p.id=pu.product_id
		 WHERE lower(p.sku)=lower('CAFE-KSB') AND pu.factor=1 ORDER BY pu.id LIMIT 1`).
		Scan(&ksbUnitID); err != nil {
		return fmt.Errorf("CAFE-KSB unit: %w", err)
	}
	var prodCount int64
	if err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM production_orders WHERE product_id=$1`, ksbProductID).Scan(&prodCount); err != nil {
		return err
	}
	if prodCount == 0 {
		now := clk.Now()
		for i := 0; i < 20; i++ {
			producedAt := now.AddDate(0, 0, -(30 - i))
			if _, err := production.PostProduction(ctx, tx, d, actor, production.ProductionOrderRequest{
				ProductUnitID: ksbUnitID,
				Quantity:      num.QtyFromInt(50),
				Notes:         fmt.Sprintf("Produksi batch #%d", i+1),
				ProducedAt:    producedAt,
			}); err != nil {
				return fmt.Errorf("produksi batch #%d: %w", i+1, err)
			}
		}
	}

	// ── 7. 500 penjualan ──────────────────────────────────────────────────────
	return createSales(ctx, tx, clk)
}

// sellUnit adalah satu unit produk yang bisa dijual dalam sesi penjualan.
type sellUnit struct {
	productUnitID uuid.UUID
	productID     uuid.UUID
	sku           string
	productName   string
	unitName      string
	factor        num.Qty
	priceRp       num.Money
	priceVersion  int64
	mode          string
}

// recipeIngr adalah satu bahan dalam resep produk RECIPE.
type recipeIngr struct {
	unitID    uuid.UUID
	productID uuid.UUID
	qty       num.Qty
}

func createSales(ctx context.Context, tx pgx.Tx, clk clock.Clock) error {
	// ── Muat info toko ────────────────────────────────────────────────────────
	var storeName, storeAddress string
	var policyVersion int64
	if err := tx.QueryRow(ctx,
		`SELECT name, address, policy_version FROM outlets WHERE id=app_outlet_id()`).
		Scan(&storeName, &storeAddress, &policyVersion); err != nil {
		return fmt.Errorf("outlet info: %w", err)
	}

	// ── Muat register dan kasir ───────────────────────────────────────────────
	var registerID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM registers ORDER BY id LIMIT 1`).Scan(&registerID); err != nil {
		return fmt.Errorf("register: %w", err)
	}
	var cashierID uuid.UUID
	var cashierName string
	if err := tx.QueryRow(ctx,
		`SELECT u.id, u.display_name FROM users u
		 JOIN user_roles ur ON ur.user_id=u.id
		 JOIN roles r ON r.id=ur.role_id
		 WHERE r.code='CASHIER' AND u.is_active ORDER BY u.username LIMIT 1`).
		Scan(&cashierID, &cashierName); err != nil {
		return fmt.Errorf("cashier: %w", err)
	}

	// ── Buat sesi kasir ───────────────────────────────────────────────────────
	sessionID := uuid.New()
	now := clk.Now()
	if _, err := tx.Exec(ctx,
		`INSERT INTO cashier_sessions(id, register_id, user_id, status, opened_at, opening_cash_rp)
		 VALUES ($1, $2, $3, 'OPEN', $4, 500000)`,
		sessionID, registerID, cashierID, now.AddDate(0, 0, -31)); err != nil {
		return fmt.Errorf("cashier session: %w", err)
	}

	// ── Muat semua unit produk yang bisa dijual ───────────────────────────────
	rows, err := tx.Query(ctx, `
		SELECT pu.id, p.id, p.sku, p.name, u.name, pu.factor,
		       COALESCE(pu.selling_price_rp, 0), pu.price_version, p.inventory_mode
		FROM product_units pu
		JOIN products p ON p.id = pu.product_id
		JOIN units u ON u.id = pu.unit_id
		WHERE pu.is_sellable AND pu.is_active AND p.is_active
		  AND p.inventory_mode IN ('POOL', 'PACKAGED', 'RECIPE')
		  AND NOT (p.sku LIKE 'CAFE-%' AND p.inventory_mode = 'POOL' AND p.sku != 'CAFE-KSB')
		ORDER BY p.inventory_mode, p.name, pu.factor`)
	if err != nil {
		return fmt.Errorf("load sellable units: %w", err)
	}
	var allUnits []sellUnit
	var tmp sellUnit
	if _, err := pgx.ForEachRow(rows, []any{
		&tmp.productUnitID, &tmp.productID, &tmp.sku, &tmp.productName, &tmp.unitName,
		&tmp.factor, &tmp.priceRp, &tmp.priceVersion, &tmp.mode,
	}, func() error {
		allUnits = append(allUnits, tmp)
		return nil
	}); err != nil {
		return fmt.Errorf("scan sellable units: %w", err)
	}

	// ── Muat baris resep untuk produk RECIPE ─────────────────────────────────
	recipeMap := map[uuid.UUID][]recipeIngr{}
	for _, u := range allUnits {
		if u.mode != inventory.Recipe {
			continue
		}
		if _, ok := recipeMap[u.productID]; ok {
			continue
		}
		lines, err := catalog.LoadRecipe(ctx, tx, u.productID)
		if err != nil {
			return fmt.Errorf("resep %s: %w", u.sku, err)
		}
		ingrs := make([]recipeIngr, len(lines))
		for i, l := range lines {
			var ingredProductID uuid.UUID
			if err := tx.QueryRow(ctx,
				`SELECT product_id FROM product_units WHERE id=$1`, l.IngredientProductUnitID).
				Scan(&ingredProductID); err != nil {
				return fmt.Errorf("ingredient product_id: %w", err)
			}
			ingrs[i] = recipeIngr{l.IngredientProductUnitID, ingredProductID, l.QtyPerBaseUnit}
		}
		recipeMap[u.productID] = ingrs
	}

	// ── Kumpulkan product_id untuk dikunci ────────────────────────────────────
	lockSet := map[uuid.UUID]bool{}
	for _, u := range allUnits {
		if u.mode == inventory.Recipe {
			for _, ingr := range recipeMap[u.productID] {
				lockSet[ingr.productID] = true
			}
		} else {
			lockSet[u.productID] = true
		}
	}
	lockIDs := make([]uuid.UUID, 0, len(lockSet))
	for id := range lockSet {
		lockIDs = append(lockIDs, id)
	}
	slices.SortFunc(lockIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })

	states, err := inventory.Lock(ctx, tx, lockIDs)
	if err != nil {
		return fmt.Errorf("lock inventories: %w", err)
	}

	// ── Pisahkan unit per kategori ────────────────────────────────────────────
	var sembakoUnits, recipeUnits, cafeKSBUnits []sellUnit
	for _, u := range allUnits {
		switch {
		case u.sku == "CAFE-KSB":
			cafeKSBUnits = append(cafeKSBUnits, u)
		case u.mode == inventory.Recipe:
			recipeUnits = append(recipeUnits, u)
		default:
			sembakoUnits = append(sembakoUnits, u)
		}
	}

	// ── Helper: pilih unit yang tersedia ─────────────────────────────────────
	rng := rand.New(rand.NewPCG(42, 1337))

	canIssue := func(u sellUnit) bool {
		s := states[u.productID]
		if s == nil {
			return false
		}
		if u.mode == inventory.Packaged {
			return s.Buckets[u.productUnitID] >= 1
		}
		return s.BaseQty.Decimal.GreaterThanOrEqual(u.factor.Decimal)
	}

	canIssueRecipe := func(u sellUnit) bool {
		for _, ingr := range recipeMap[u.productID] {
			s := states[ingr.productID]
			if s == nil || !s.BaseQty.Decimal.GreaterThanOrEqual(ingr.qty.Decimal) {
				return false
			}
		}
		return len(recipeMap[u.productID]) > 0
	}

	pickFrom := func(pool []sellUnit) (sellUnit, bool) {
		if len(pool) == 0 {
			return sellUnit{}, false
		}
		n := len(pool)
		start := rng.IntN(n)
		for i := 0; i < n; i++ {
			u := pool[(start+i)%n]
			var ok bool
			if u.mode == inventory.Recipe {
				ok = canIssueRecipe(u)
			} else {
				ok = canIssue(u)
			}
			if ok {
				return u, true
			}
		}
		return sellUnit{}, false
	}

	// ── Hasilkan 500 penjualan ────────────────────────────────────────────────
	type saleItem struct {
		id            uuid.UUID
		productUnitID uuid.UUID
		productID     uuid.UUID
		sku           string
		productName   string
		unitName      string
		factor        num.Qty
		priceRp       num.Money
		priceVersion  int64
		qty           num.Qty
		baseQty       num.Qty
		lineTotal     num.Money
		cogsRp        num.Money
	}

	qty1 := num.QtyFromInt(1)

	for saleNo := 1; saleNo <= 500; saleNo++ {
		saleID := uuid.New()

		// Waktu acak dalam 30 hari terakhir, jam 08.00–17.59
		dayOffset := rng.IntN(30)
		hourOffset := time.Duration(rng.IntN(10)+8) * time.Hour
		minOffset := time.Duration(rng.IntN(60)) * time.Minute
		saleTime := now.AddDate(0, 0, -dayOffset).Truncate(24 * time.Hour).Add(hourOffset).Add(minOffset)

		// 1–2 item per transaksi
		itemCount := 1
		if rng.IntN(10) < 3 {
			itemCount = 2
		}

		var items []saleItem
		var allMoves []inventory.Movement

		for i := 0; i < itemCount; i++ {
			// Kategori: 0–5 sembako, 6–7 RECIPE, 8–9 CAFE-KSB
			cat := rng.IntN(10)
			var chosen sellUnit
			var found bool
			switch {
			case cat < 6:
				chosen, found = pickFrom(sembakoUnits)
				if !found {
					chosen, found = pickFrom(recipeUnits)
				}
			case cat < 8:
				chosen, found = pickFrom(recipeUnits)
				if !found {
					chosen, found = pickFrom(sembakoUnits)
				}
			default:
				chosen, found = pickFrom(cafeKSBUnits)
				if !found {
					chosen, found = pickFrom(sembakoUnits)
				}
			}
			if !found {
				continue
			}

			itemID := uuid.New()
			baseQty := num.Qty{Decimal: qty1.Decimal.Mul(chosen.factor.Decimal)}
			lineTotal, ltErr := num.LineTotal(qty1, chosen.priceRp)
			if ltErr != nil {
				continue
			}

			var itemCogs num.Money
			if chosen.mode == inventory.Recipe {
				// Issue setiap bahan resep
				for j, ingr := range recipeMap[chosen.productID] {
					issueQty := num.Qty{Decimal: baseQty.Decimal.Mul(ingr.qty.Decimal)}
					s := states[ingr.productID]
					moves, cogMap, issErr := s.Issue("SALE", []inventory.IssueLine{{
						SourceItemID:  itemID,
						ProductUnitID: ingr.unitID,
						Quantity:      issueQty,
						LineNo:        j + 1,
					}})
					if issErr != nil {
						break
					}
					allMoves = append(allMoves, moves...)
					if c, ok := cogMap[itemID]; ok {
						itemCogs, _ = num.AddMoney(itemCogs, c)
					}
				}
			} else {
				// Issue langsung dari inventori POOL/PACKAGED
				s := states[chosen.productID]
				moves, cogMap, issErr := s.Issue("SALE", []inventory.IssueLine{{
					SourceItemID:  itemID,
					ProductUnitID: chosen.productUnitID,
					Quantity:      qty1,
					LineNo:        i + 1,
				}})
				if issErr != nil {
					continue
				}
				allMoves = append(allMoves, moves...)
				itemCogs = cogMap[itemID]
			}

			items = append(items, saleItem{
				id:            itemID,
				productUnitID: chosen.productUnitID,
				productID:     chosen.productID,
				sku:           chosen.sku,
				productName:   chosen.productName,
				unitName:      chosen.unitName,
				factor:        chosen.factor,
				priceRp:       chosen.priceRp,
				priceVersion:  chosen.priceVersion,
				qty:           qty1,
				baseQty:       baseQty,
				lineTotal:     lineTotal,
				cogsRp:        itemCogs,
			})
		}

		if len(items) == 0 {
			continue
		}

		// Simpan mutasi inventori
		if _, err := inventory.Save(ctx, tx, "SALE", saleID, states, allMoves); err != nil {
			return fmt.Errorf("save inventori sale %d: %w", saleNo, err)
		}

		// Nomor urut penjualan
		var sequence int64
		if err := tx.QueryRow(ctx, `SELECT next_number('sale')`).Scan(&sequence); err != nil {
			return fmt.Errorf("sale number: %w", err)
		}
		saleNumber := fmt.Sprintf("SL-%06d", sequence)

		// Hitung total
		var totalRp, totalCogsRp num.Money
		for _, it := range items {
			totalRp, _ = num.AddMoney(totalRp, it.lineTotal)
			totalCogsRp, _ = num.AddMoney(totalCogsRp, it.cogsRp)
		}

		// INSERT sales
		if _, err := tx.Exec(ctx,
			`INSERT INTO sales(id, number, cashier_session_id, cashier_id, store_name_snapshot,
			 store_address_snapshot, cashier_name_snapshot, status, total_rp, cogs_rp,
			 posted_at, policy_version, eligibility_confirmed)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,'POSTED',$8,$9,$10,$11,false)`,
			saleID, saleNumber, sessionID, cashierID, storeName, storeAddress, cashierName,
			totalRp, totalCogsRp, saleTime, policyVersion); err != nil {
			return fmt.Errorf("insert sale: %w", err)
		}

		// INSERT sale_items
		for lineNo, it := range items {
			if _, err := tx.Exec(ctx,
				`INSERT INTO sale_items(id, sale_id, line_no, product_id, product_unit_id,
				 sku_snapshot, product_name_snapshot, unit_name_snapshot, factor_snapshot,
				 quantity, base_qty, unit_price_rp, price_version, line_total_rp, cogs_rp)
				 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
				it.id, saleID, lineNo+1, it.productID, it.productUnitID,
				it.sku, it.productName, it.unitName, it.factor,
				it.qty, it.baseQty, it.priceRp, it.priceVersion, it.lineTotal, it.cogsRp); err != nil {
				return fmt.Errorf("insert sale_item: %w", err)
			}
		}

		// INSERT sale_payments (CASH)
		tendered := num.Money((int64(totalRp) + 999) / 1000 * 1000)
		if tendered < totalRp {
			tendered = totalRp
		}
		change := num.Money(int64(tendered) - int64(totalRp))
		if _, err := tx.Exec(ctx,
			`INSERT INTO sale_payments(id, sale_id, method, amount_rp, tendered_rp, change_rp, verification, recorded_at)
			 VALUES ($1,$2,'CASH',$3,$4,$5,'MANUAL',$6)`,
			uuid.New(), saleID, totalRp, tendered, change, saleTime); err != nil {
			return fmt.Errorf("insert sale_payment: %w", err)
		}
	}

	// Tutup sesi kasir setelah semua penjualan selesai.
	if _, err := tx.Exec(ctx,
		`UPDATE cashier_sessions
		 SET status='CLOSED', closed_at=$1, expected_cash_rp=opening_cash_rp,
		     actual_cash_rp=opening_cash_rp, variance_rp=0
		 WHERE id=$2`,
		now, sessionID); err != nil {
		return fmt.Errorf("close cashier session: %w", err)
	}

	return nil
}
