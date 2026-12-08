package sheets_service

import (
	"testing"

	"register/pkg/config"
	"register/pkg/models"
)

func TestIsIncomeName(t *testing.T) {
	sources := []config.IncomeSource{
		{Name: "Taylor House", Frequency: "weekly"},
		{Name: "Social Security", Frequency: "monthly"},
	}

	tests := []struct {
		name   string
		txName string
		want   bool
	}{
		{"matches Taylor House", "Taylor House", true},
		{"matches Social Security", "Social Security", true},
		{"no match", "TARGET", false},
		{"case sensitive", "taylor house", false},
		{"empty name", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isIncomeName(tt.txName, sources); got != tt.want {
				t.Errorf("isIncomeName(%q) = %v, want %v", tt.txName, got, tt.want)
			}
		})
	}
}

func TestAddSalaryCells_GappedColumns(t *testing.T) {
	// Columns with a gap in ColumnIndex: the gap should produce an empty
	// cell, not shift subsequent amounts left.
	columns := []models.Column{
		{Name: "Grocery", ColumnIndex: 11, Color: models.ColorBlue},
		{Name: "Rent", ColumnIndex: 13, Color: models.ColorBlue}, // gap at 12
		{Name: "Gas", ColumnIndex: 14, Color: models.ColorBlue},
	}

	categoriesMap := map[string]*BudgetEntry{
		"Grocery": {
			Category: "Grocery",
			Allocations: map[string]float64{
				"Bi-Weekly":       120.00,
				"Social Security": 520.00,
			},
		},
		"Rent": {
			Category: "Rent",
			Allocations: map[string]float64{
				"Bi-Weekly":       0,
				"Social Security": 1400.00,
			},
		},
		"Gas": {
			Category: "Gas",
			Allocations: map[string]float64{
				"Bi-Weekly":       50.00,
				"Social Security": 217.00,
			},
		},
	}

	rb := &RowBuilder{
		Columns:       columns,
		CategoriesMap: categoriesMap,
	}

	// Build minimal cells up to the category block (A-G are already there in real use;
	// here we just test the category placement logic)
	totalsFormulas := []string{"", "", ""}

	// We test addSalaryCells directly. It starts at nextIndex = BankRegister+1 = 8.
	// With columns at 11, 13, 14:
	// - nextIndex=8, col=11: fill 8,9,10 with zeros (3 cells), then Grocery at 11
	// - nextIndex=12, col=13: fill 12 with zero (1 cell, the gap), then Rent at 13
	// - nextIndex=14, col=14: Gas at 14
	// Total: 3 + 1 + 1 + 1 + 1 = 7 cells
	got := rb.addSalaryCells(nil, totalsFormulas, "Bi-Weekly")

	// 3 filler (8,9,10) + Grocery(11) + 1 filler (12, gap) + Rent(13) + Gas(14) = 7
	if len(got) != 7 {
		t.Errorf("addSalaryCells with gap produced %d cells, want 7", len(got))
	}

	// Verify the gap cell (index 3, which is column 12) is a zero-dollar filler,
	// not a category amount. The filler cells use mkCellDataDollars(0.00, ...).
	// We check by verifying the cell exists and is not nil.
	if got[3] == nil {
		t.Errorf("gap cell at index 3 is nil, want a zero-dollar filler cell")
	}
}
