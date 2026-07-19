package business

import "strings"

const (
	TypeGrocery           = "grocery"
	TypeCafeRestaurant    = "cafe_restaurant"
	TypePharmacy          = "pharmacy"
	TypeBuildingMaterials = "building_materials"
	TypeFurniture         = "furniture"
	TypeWorkshopSparepart = "workshop_spareparts"
)

type UnitTemplate struct {
	Code           string
	Name           string
	AllowsFraction bool
}

type Profile struct {
	Type       string
	Name       string
	Categories []string
	Units      []UnitTemplate
}

var profiles = map[string]Profile{
	TypeGrocery: {
		Type: TypeGrocery,
		Name: "Toko sembako",
		Categories: []string{
			"Sembako", "Bumbu & bahan masak", "Makanan instan", "Minuman",
			"Makanan ringan", "Rokok", "Perawatan diri", "Perawatan rumah",
			"Produk bayi", "Produk rumah tangga",
		},
		Units: []UnitTemplate{
			{Code: "PCS", Name: "Pcs"},
			{Code: "BTG", Name: "Batang"},
			{Code: "BKS", Name: "Bungkus"},
			{Code: "SLOP", Name: "Slop"},
			{Code: "BALL", Name: "Ball"},
			{Code: "PACK", Name: "Pak"},
			{Code: "BOX", Name: "Dus"},
			{Code: "BTL", Name: "Botol"},
			{Code: "SACHET", Name: "Sachet"},
			{Code: "CAN", Name: "Kaleng"},
			{Code: "BAG", Name: "Karung"},
			{Code: "BUNDLE", Name: "Ikat"},
			{Code: "KG", Name: "Kilogram", AllowsFraction: true},
			{Code: "GR", Name: "Gram", AllowsFraction: true},
			{Code: "L", Name: "Liter", AllowsFraction: true},
			{Code: "ML", Name: "Mililiter", AllowsFraction: true},
		},
	},
	TypeCafeRestaurant: {
		Type: TypeCafeRestaurant,
		Name: "Kafe & restoran",
		Categories: []string{
			"Menu makanan", "Menu minuman", "Bahan baku", "Topping",
			"Kemasan", "Makanan siap jual", "Minuman siap jual", "Jasa",
		},
		Units: []UnitTemplate{
			{Code: "PCS", Name: "Pcs"},
			{Code: "PORTION", Name: "Porsi"},
			{Code: "CUP", Name: "Gelas"},
			{Code: "BTL", Name: "Botol"},
			{Code: "PACK", Name: "Pak"},
			{Code: "BOX", Name: "Dus"},
			{Code: "KG", Name: "Kilogram", AllowsFraction: true},
			{Code: "GR", Name: "Gram", AllowsFraction: true},
			{Code: "L", Name: "Liter", AllowsFraction: true},
			{Code: "ML", Name: "Mililiter", AllowsFraction: true},
		},
	},
	TypePharmacy: {
		Type: TypePharmacy,
		Name: "Apotek",
		Categories: []string{
			"Obat bebas", "Obat resep", "Vitamin & suplemen", "Alat kesehatan",
			"Perawatan tubuh", "Ibu & anak", "Obat luar", "Produk kebersihan",
		},
		Units: []UnitTemplate{
			{Code: "PCS", Name: "Pcs"},
			{Code: "TABLET", Name: "Tablet"},
			{Code: "CAPSULE", Name: "Kapsul"},
			{Code: "STRIP", Name: "Strip"},
			{Code: "BLISTER", Name: "Blister"},
			{Code: "BTL", Name: "Botol"},
			{Code: "TUBE", Name: "Tube"},
			{Code: "BOX", Name: "Dus"},
			{Code: "ML", Name: "Mililiter", AllowsFraction: true},
			{Code: "GR", Name: "Gram", AllowsFraction: true},
		},
	},
	TypeBuildingMaterials: {
		Type: TypeBuildingMaterials,
		Name: "Toko bangunan",
		Categories: []string{
			"Semen", "Besi & baja", "Cat", "Kayu & papan", "Plumbing",
			"Kelistrikan", "Perkakas", "Atap & plafon", "Keramik & lantai",
		},
		Units: []UnitTemplate{
			{Code: "PCS", Name: "Pcs"},
			{Code: "SACK", Name: "Sak"},
			{Code: "ROD", Name: "Batang"},
			{Code: "SHEET", Name: "Lembar"},
			{Code: "M", Name: "Meter", AllowsFraction: true},
			{Code: "ROLL", Name: "Rol"},
			{Code: "KG", Name: "Kilogram", AllowsFraction: true},
			{Code: "L", Name: "Liter", AllowsFraction: true},
			{Code: "BOX", Name: "Dus"},
		},
	},
	TypeFurniture: {
		Type: TypeFurniture,
		Name: "Toko mebel",
		Categories: []string{
			"Kursi", "Meja", "Lemari", "Tempat tidur", "Sofa", "Rak",
			"Aksesori mebel", "Bahan mebel", "Jasa perakitan",
		},
		Units: []UnitTemplate{
			{Code: "PCS", Name: "Pcs"},
			{Code: "UNIT", Name: "Unit"},
			{Code: "SET", Name: "Set"},
			{Code: "SHEET", Name: "Lembar"},
			{Code: "M", Name: "Meter", AllowsFraction: true},
			{Code: "ROLL", Name: "Rol"},
			{Code: "BOX", Name: "Dus"},
		},
	},
	TypeWorkshopSparepart: {
		Type: TypeWorkshopSparepart,
		Name: "Bengkel & sparepart",
		Categories: []string{
			"Oli & pelumas", "Suku cadang mesin", "Kelistrikan", "Ban & roda",
			"Aksesori kendaraan", "Perkakas bengkel", "Bahan habis pakai", "Jasa bengkel",
		},
		Units: []UnitTemplate{
			{Code: "PCS", Name: "Pcs"},
			{Code: "UNIT", Name: "Unit"},
			{Code: "SET", Name: "Set"},
			{Code: "PAIR", Name: "Pasang"},
			{Code: "BTL", Name: "Botol"},
			{Code: "L", Name: "Liter", AllowsFraction: true},
			{Code: "ML", Name: "Mililiter", AllowsFraction: true},
			{Code: "BOX", Name: "Dus"},
			{Code: "ROLL", Name: "Rol"},
		},
	},
}

func NormalizeType(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func IsValidType(value string) bool {
	_, ok := profiles[NormalizeType(value)]
	return ok
}

func ProfileFor(value string) (Profile, bool) {
	profile, ok := profiles[NormalizeType(value)]
	return profile, ok
}

func Types() []string {
	return []string{
		TypeGrocery,
		TypeCafeRestaurant,
		TypePharmacy,
		TypeBuildingMaterials,
		TypeFurniture,
		TypeWorkshopSparepart,
	}
}
