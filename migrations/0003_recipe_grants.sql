-- Migrasi ketiga: lengkapi izin DELETE untuk pos_app di tabel resep.
-- Migration 0002 hanya memberi SELECT,INSERT; SaveRecipe butuh DELETE untuk replace.
GRANT DELETE ON product_recipe_lines TO pos_app;
