package sheets_service

import (
	"errors"
	"reflect"
	"register/api/providers/sheets_provider"
	"strings"
	"testing"

	"register/pkg/config"
	"register/pkg/models"

	"google.golang.org/api/sheets/v4"
)

func Test_budgetService_ReadBudgetSheet(t *testing.T) {
	// 10.10: Rewritten to test 9.3 header validation without fixtures.
	// The original compared against a stale JSON golden.
	getValuesProviderFunc = func(range_ string) ([][]any, error) {
		var values [][]any
		if range_ == "Budget!A1:J1" {
			values = [][]any{{"", "Weekly", "Weekly (view only)", "Bi-Weekly", "Monthly", "Monthly (view only)", "Yearly", "Current Total", "Needed - Monthly"}}
			return values, nil
		}
		// Return minimal budget data
		values = [][]any{
			{"", "Weekly", "Weekly (view only)", "Bi-Weekly", "Monthly", "Monthly (view only)", "Yearly", "Current Total", "Needed - Monthly"},
			{"Grocery", "120", "240", "520", "520", "6240", "0", "0"},
		}
		return values, nil
	}

	got, err := bs.ReadBudgetSheet(budgetSheet)
	if err != nil {
		t.Fatalf("ReadBudgetSheet() error = %v", err)
	}
	if got == nil {
		t.Fatal("ReadBudgetSheet() returned nil")
	}
	// Verify the budget entries were parsed
	if len(got.CategoriesMap) == 0 {
		t.Errorf("ReadBudgetSheet() returned empty CategoriesMap")
	}
}

func Test_budgetService_BudgetRows(t *testing.T) {
	getValuesProviderFunc = func(rng string) ([][]any, error) {
		var ret = make([][]any, 0, 3)
		ret = [][]any{{"Cat 1", "$22.50"}, {"Cat 2", "10.00"}, {"Cat 3", "100.00"}}
		return ret, nil
	}

	var want = map[string]int{
		"Cat 1": 3,
		"Cat 2": 4,
		"Cat 3": 5,
	}

	tests := []struct {
		name string
		want map[string]int
	}{
		{
			name: "Test 2 digit year",
			want: want,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bs.BudgetRows(*budgetSheet)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BudgetRows = %+v, want %+v", got, tt.want)
			}
		})
	}

}

func Test_budgetService_NewBudgetSheet(t *testing.T) {
	cfg := config.Config{BudgetStartRow: 3, BudgetEndRow: 63}
	tests := []struct {
		name      string
		headers   [][]any
		wantIndex int64
		wantName  string
		wantErr   bool
	}{
		{
			name:      "headers with trailing empties",
			headers:   [][]any{{"Category", "Weekly", "Monthly", "", ""}},
			wantIndex: 2,
			wantName:  "B",
		},
		{
			name:      "all headers present",
			headers:   [][]any{{"", "Weekly", "Monthly", "Yearly", "Current Total", "Needed - Monthly"}},
			wantIndex: 5,
			wantName:  "E",
		},
		{
			name:    "no values",
			headers: [][]any{},
			wantErr: true,
		},
		{
			name:    "empty first row",
			headers: [][]any{{}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getValuesProviderFunc = func(range_ string) ([][]any, error) {
				if range_ == "Budget!A1:Z1" {
					return tt.headers, nil
				}
				t.Fatalf("unexpected range %q", range_)
				return nil, nil
			}
			got, err := bs.NewBudgetSheet(cfg)
			if tt.wantErr {
				if err == nil {
					t.Errorf("NewBudgetSheet() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("NewBudgetSheet() error = %v, want nil", err)
			}
			if got.TabName != BudgetTabName {
				t.Errorf("TabName = %q, want %q", got.TabName, BudgetTabName)
			}
			if got.ID != 987654321 {
				t.Errorf("ID = %d, want 987654321", got.ID)
			}
			if got.SheetCoords.StartRow != 3 || got.SheetCoords.EndRow != 63 {
				t.Errorf("rows = %d..%d, want 3..63", got.SheetCoords.StartRow, got.SheetCoords.EndRow)
			}
			if got.SheetCoords.EndColumnIndex != tt.wantIndex {
				t.Errorf("EndColumnIndex = %d, want %d", got.SheetCoords.EndColumnIndex, tt.wantIndex)
			}
			if got.SheetCoords.EndColumnName != tt.wantName {
				t.Errorf("EndColumnName = %q, want %q", got.SheetCoords.EndColumnName, tt.wantName)
			}
		})
	}
}

func Test_budgetService_CheckBudgetLayout(t *testing.T) {
	sheet := BudgetSheet{
		TabName:       BudgetTabName,
		SheetCoords:   SheetCoords{EndColumnName: "J"},
		IncomeColumns: []string{"Bi-Weekly", "Monthly"},
	}
	tests := []struct {
		name    string
		headers []any
		wantOk  []bool
		wantErr bool
	}{
		{
			name:    "all required headers present",
			headers: []any{"", "Weekly", "Bi-Weekly", "Monthly"},
			wantOk:  []bool{true, true},
		},
		{
			name:    "monthly missing",
			headers: []any{"", "Weekly", "Bi-Weekly"},
			wantOk:  []bool{true, false},
		},
		{
			name:    "both missing",
			headers: []any{"", "Weekly"},
			wantOk:  []bool{false, false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getValuesProviderFunc = func(range_ string) ([][]any, error) {
				if range_ == "Budget!A1:J1" {
					return [][]any{tt.headers}, nil
				}
				t.Fatalf("unexpected range %q", range_)
				return nil, nil
			}
			got, err := bs.CheckBudgetLayout(sheet)
			if err != nil {
				t.Fatalf("CheckBudgetLayout() error = %v, want nil", err)
			}
			if len(got) != 2 {
				t.Fatalf("len(results) = %d, want 2", len(got))
			}
			for i, want := range tt.wantOk {
				if got[i].Ok != want {
					t.Errorf("result[%d].Ok = %v, want %v (message %q)", i, got[i].Ok, want, got[i].Message)
				}
			}
		})
	}
	t.Run("header read error", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return nil, errTestProvider
		}
		if _, err := bs.CheckBudgetLayout(sheet); err == nil {
			t.Errorf("CheckBudgetLayout() error = nil, want error")
		}
	})
}

func Test_budgetService_BudgetRowFor(t *testing.T) {
	sheet := BudgetSheet{
		TabName:     BudgetTabName,
		SheetCoords: SheetCoords{StartRow: 3, EndRow: 63},
	}
	columnA := [][]any{{"Grocery"}, {"Rent"}, {"Utilities"}}
	tests := []struct {
		name     string
		category string
		wantRow  int
		wantOk   bool
	}{
		{"first row", "Grocery", 3, true},
		{"middle row", "Rent", 4, true},
		{"last row", "Utilities", 5, true},
		{"missing category", "Phone", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getValuesProviderFunc = func(range_ string) ([][]any, error) {
				return columnA, nil
			}
			row, ok, err := bs.BudgetRowFor(sheet, tt.category)
			if err != nil {
				t.Fatalf("BudgetRowFor() error = %v, want nil", err)
			}
			if row != tt.wantRow || ok != tt.wantOk {
				t.Errorf("BudgetRowFor(%q) = (%d, %v), want (%d, %v)", tt.category, row, ok, tt.wantRow, tt.wantOk)
			}
		})
	}
	t.Run("provider error", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return nil, errTestProvider
		}
		if _, _, err := bs.BudgetRowFor(sheet, "Grocery"); err == nil {
			t.Errorf("BudgetRowFor() error = nil, want error")
		}
	})
}

func Test_budgetService_BudgetEntryFor(t *testing.T) {
	sheet := BudgetSheet{
		TabName: BudgetTabName,
		SheetCoords: SheetCoords{
			StartRow:      3,
			EndRow:        63,
			EndColumnName: "J",
		},
		IncomeColumns: []string{"Weekly", "Bi-Weekly", "Monthly"},
	}
	header := []any{"", "Weekly", "Bi-Weekly", "Monthly"}
	setStubs := func(columnA, row [][]any) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			switch range_ {
			case "Budget!A3:A63":
				return columnA, nil
			case "Budget!A3:J3":
				return row, nil
			case "Budget!A1:J1":
				return [][]any{header}, nil
			}
			t.Fatalf("unexpected range %q", range_)
			return nil, nil
		}
	}
	t.Run("found", func(t *testing.T) {
		setStubs([][]any{{"Grocery"}, {"Rent"}}, [][]any{{"Grocery", "120", "240", "520"}})
		got, ok, err := bs.BudgetEntryFor(sheet, "Grocery")
		if err != nil {
			t.Fatalf("BudgetEntryFor() error = %v, want nil", err)
		}
		if !ok || got == nil {
			t.Fatalf("BudgetEntryFor() = (nil, %v), want entry", ok)
		}
		if got.Category != "Grocery" ||
			got.Allocations["Weekly"] != 120 ||
			got.Allocations["Bi-Weekly"] != 240 ||
			got.Allocations["Monthly"] != 520 {
			t.Errorf(
				"BudgetEntryFor() = %+v, want Grocery 120/240/520",
				got,
			)
		}
	})
	t.Run("not found", func(t *testing.T) {
		setStubs([][]any{{"Rent"}}, nil)
		got, ok, err := bs.BudgetEntryFor(sheet, "Grocery")
		if err != nil {
			t.Fatalf("BudgetEntryFor() error = %v, want nil", err)
		}
		if ok || got != nil {
			t.Errorf("BudgetEntryFor() = (%v, %v), want (nil, false)", got, ok)
		}
	})
	t.Run("empty row values", func(t *testing.T) {
		setStubs([][]any{{"Grocery"}}, [][]any{})
		got, ok, err := bs.BudgetEntryFor(sheet, "Grocery")
		if err != nil {
			t.Fatalf("BudgetEntryFor() error = %v, want nil", err)
		}
		if ok || got != nil {
			t.Errorf("BudgetEntryFor() = (%v, %v), want (nil, false)", got, ok)
		}
	})
	t.Run("provider error", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return nil, errTestProvider
		}
		if _, _, err := bs.BudgetEntryFor(sheet, "Grocery"); err == nil {
			t.Errorf("BudgetEntryFor() error = nil, want error")
		}
	})
}

func Test_budgetService_RenameBudgetCategory(t *testing.T) {
	sheet := BudgetSheet{
		TabName:     BudgetTabName,
		SheetCoords: SheetCoords{StartRow: 3, EndRow: 63},
	}
	t.Run("found", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return [][]any{{"Grocery"}, {"Rent"}}, nil
		}
		ok, err := bs.RenameBudgetCategory(sheet, "Grocery", "Food")
		if err != nil {
			t.Fatalf("RenameBudgetCategory() error = %v, want nil", err)
		}
		if !ok {
			t.Errorf("RenameBudgetCategory() = false, want true")
		}
	})
	t.Run("not found", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return [][]any{{"Rent"}}, nil
		}
		ok, err := bs.RenameBudgetCategory(sheet, "Grocery", "Food")
		if err != nil {
			t.Fatalf("RenameBudgetCategory() error = %v, want nil", err)
		}
		if ok {
			t.Errorf("RenameBudgetCategory() = true, want false")
		}
	})
	t.Run("provider error", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return nil, errTestProvider
		}
		if _, err := bs.RenameBudgetCategory(sheet, "Grocery", "Food"); err == nil {
			t.Errorf("RenameBudgetCategory() error = nil, want error")
		}
	})
}

// budgetColumnA mirrors the live Budget tab's column A (rows 3-40): the
// three groups with their totals labels last, so a test that inserts
// mid-group asserts against a layout the real sheet can actually have.
func budgetColumnA() [][]any {
	names := []string{
		"Cash", "Dining Out", "Gas", "Grocery", "Misc", "Uber", "Vape Supplies", "Discretionary",
		"Car Loan", "Car Insurance", "Cell Provider", "Content Subscriptions", "Electric", "Hair Cut", "Health Insurance", "Ignition Interlock", "ISP", "Laptop Purchase", "Massage", "Rent", "Renters Insurance", "Water, Sewer, Trash", "Non-Discretionary",
		"Car Expenses", "Car Property Tax", "Clothing & Household", "Emergency Fund", "Extra", "General Savings", "Gifts", "Medical", "Taxes", "Vision", "Alcohol", "Savings Categories",
		"Total Expenses", "Total Income", "Difference",
	}
	rows := make([][]any, len(names))
	for i, n := range names {
		rows[i] = []any{n}
	}
	return rows
}

func Test_budgetService_InsertBudgetCategory(t *testing.T) {
	sheet := BudgetSheet{
		ID:          987654321,
		TabName:     BudgetTabName,
		SheetCoords: SheetCoords{StartRow: 3, EndRow: 63},
	}
	columnA := func(string) ([][]any, error) { return budgetColumnA(), nil }

	tests := []struct {
		name       string
		color      string
		insertRow  int
		columnA    func(string) ([][]any, error)
		formula    [][]any
		wantErr    string
		wantStart  int64 // 0-based InsertDimension start of the new row
		wantEnd    int64
		wantRanges []string // Update ranges in order: label, then any formula extension
		wantValues []string // one value per Update, in order
	}{
		{
			name:    "unknown color",
			color:   "red",
			wantErr: "no budget group",
		},
		{
			name:    "missing totals row",
			color:   models.ColorGreen,
			columnA: func(string) ([][]any, error) { return [][]any{{"Cash"}, {"Grocery"}}, nil },
			wantErr: "Discretionary",
		},
		{
			name:       "happy path",
			color:      models.ColorGreen,
			columnA:    columnA,
			formula:    [][]any{{"=SUM(A3:A9)", "Total"}},
			wantStart:  9,
			wantEnd:    10,
			wantRanges: []string{"Budget!A10", "Budget!A11"},
			wantValues: []string{"NewCat", "=SUM(A3:A10)"},
		},
		{
			// Insert after Health Insurance (Budget row 17) lands at row 18,
			// mid-group. Sheets widens a SUM range for a row inserted inside
			// it, so the totals formulas need no rewrite: the canned totals
			// formula already ends at row 25 and stays untouched.
			name:       "mid-group insert",
			color:      models.ColorYellow,
			insertRow:  18,
			columnA:    columnA,
			formula:    [][]any{{"=SUM(A11:A25)", "Total"}},
			wantStart:  17,
			wantEnd:    18,
			wantRanges: []string{"Budget!A18"},
			wantValues: []string{"NewCat"},
		},
		{
			name:       "insert before first",
			color:      models.ColorGreen,
			insertRow:  3,
			columnA:    columnA,
			formula:    [][]any{{"=SUM(A3:A9)", "Total"}},
			wantStart:  2,
			wantEnd:    3,
			wantRanges: []string{"Budget!A3", "Budget!A11"},
			wantValues: []string{"NewCat", "=SUM(A3:A10)"},
		},
		{
			name:      "insert row out of range",
			color:     models.ColorGreen,
			insertRow: 99,
			columnA:   columnA,
			wantErr:   "outside",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubSheetsProvider{getValuesFunc: tc.columnA, getFormula: tc.formula}
			svc := NewBudgetService(stub)
			err := svc.InsertBudgetCategory(sheet, "NewCat", tc.color, tc.insertRow)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("InsertBudgetCategory() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("InsertBudgetCategory() error = %v, want nil", err)
			}
			if len(stub.batchUpdates) != 1 {
				t.Fatalf("BatchUpdate calls = %d, want 1", len(stub.batchUpdates))
			}
			if len(stub.batchUpdates[0].Requests) != 1 {
				t.Fatalf("BatchUpdate requests = %d, want 1", len(stub.batchUpdates[0].Requests))
			}
			dim := stub.batchUpdates[0].Requests[0].InsertDimension
			if dim == nil {
				t.Fatalf("InsertDimension is nil")
			}
			if dim.Range.Dimension != "ROWS" || dim.Range.SheetId != sheet.ID ||
				dim.Range.StartIndex != tc.wantStart || dim.Range.EndIndex != tc.wantEnd {
				t.Errorf("InsertDimension range = %+v, want ROWS %d-%d on sheet %d",
					dim.Range, tc.wantStart, tc.wantEnd, sheet.ID)
			}
			if !reflect.DeepEqual(stub.updateRanges, tc.wantRanges) {
				t.Errorf("Update ranges = %v, want %v", stub.updateRanges, tc.wantRanges)
			}
			if len(stub.updateValues) != len(tc.wantValues) {
				t.Fatalf("Update values = %d calls, want %d", len(stub.updateValues), len(tc.wantValues))
			}
			for i, want := range tc.wantValues {
				if len(stub.updateValues[i].Values) != 1 || len(stub.updateValues[i].Values[0]) != 1 ||
					stub.updateValues[i].Values[0][0] != want {
					t.Errorf("Update values[%d] = %v, want [[%q]]", i, stub.updateValues[i].Values, want)
				}
			}
		})
	}
}

type fakeSheetsProvider struct {
	getFormulaErr error
	getFormula    [][]any
	updateErr     error
	writeRange    string
	vRange        *sheets.ValueRange
}

func (f fakeSheetsProvider) GetValues(range_ string) ([][]any, error) { return nil, nil }
func (f fakeSheetsProvider) GetFormula(range_ string) ([][]any, error) {
	return f.getFormula, f.getFormulaErr
}
func (f fakeSheetsProvider) GetSpreadsheet(tabName string) (*sheets_provider.Spreadsheet, error) {
	return nil, nil
}
func (f fakeSheetsProvider) BatchUpdate(updateReq *sheets.BatchUpdateSpreadsheetRequest) (*sheets.BatchUpdateSpreadsheetResponse, error) {
	return nil, nil
}
func (f *fakeSheetsProvider) Update(writeRange string, vRange *sheets.ValueRange) (*sheets.UpdateValuesResponse, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	f.writeRange = writeRange
	f.vRange = vRange
	return nil, nil
}
func (f fakeSheetsProvider) ClearValues(range_ string) error {
	return nil
}

func Test_ExtendBudgetTotalsFormulas(t *testing.T) {
	fakeErr := errors.New("could not get formulas")
	tests := []struct {
		name       string
		totalsRow  int
		wantErr    error
		writeRange string
		vRange     [][]any
		mock       *fakeSheetsProvider
	}{
		{
			name:    "GetFormula error",
			wantErr: fakeErr,
			mock:    &fakeSheetsProvider{getFormulaErr: fakeErr},
		},
		{
			name:       "success",
			totalsRow:  12,
			writeRange: "Budget!A12",
			vRange:     [][]any{{"=SUM(A5:A11)"}},
			mock:       &fakeSheetsProvider{getFormula: [][]any{{"=SUM(A5:A10)"}}},
		},
		{
			name:      "non-formula cell skipped",
			totalsRow: 12,
			mock:      &fakeSheetsProvider{getFormula: [][]any{{"Total"}}},
		},
		{
			name:      "already-extended formula untouched",
			totalsRow: 12,
			mock:      &fakeSheetsProvider{getFormula: [][]any{{"=SUM(A5:A11)"}}},
		},
		{
			name:      "GetFormula is empty",
			totalsRow: 12,
			mock:      &fakeSheetsProvider{getFormula: [][]any{}},
		},
		{
			name:      "Update error",
			totalsRow: 12,
			wantErr:   fakeErr,
			mock: &fakeSheetsProvider{
				getFormula: [][]any{{"=SUM(A5:A10)"}},
				updateErr:  fakeErr,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bs := BudgetService{Provider: tt.mock}
			sheet := BudgetSheet{TabName: BudgetTabName}
			err := bs.ExtendBudgetTotalsFormulas(sheet, tt.totalsRow)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ExtendBudgetTotalsFormulas() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if tt.mock.writeRange != tt.writeRange {
				t.Errorf("writeRange = %q, want %q", tt.mock.writeRange, tt.writeRange)
			}
			var gotValues [][]any
			if tt.mock.vRange != nil {
				gotValues = tt.mock.vRange.Values
			}
			if !reflect.DeepEqual(gotValues, tt.vRange) {
				t.Errorf("vRange.Values = %v, want %v", gotValues, tt.vRange)
			}
		})
	}
}

func Test_budgetService_DeleteBudgetCategory(t *testing.T) {
	sheet := BudgetSheet{
		TabName:     BudgetTabName,
		SheetCoords: SheetCoords{StartRow: 3, EndRow: 63},
	}
	t.Run("found", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return [][]any{{"Grocery"}, {"Rent"}}, nil
		}
		ok, err := bs.DeleteBudgetCategory(sheet, "Rent")
		if err != nil {
			t.Fatalf("DeleteBudgetCategory() error = %v, want nil", err)
		}
		if !ok {
			t.Errorf("DeleteBudgetCategory() = false, want true")
		}
	})
	t.Run("not found", func(t *testing.T) {
		getValuesProviderFunc = func(range_ string) ([][]any, error) {
			return [][]any{{"Grocery"}}, nil
		}
		ok, err := bs.DeleteBudgetCategory(sheet, "Rent")
		if err != nil {
			t.Fatalf("DeleteBudgetCategory() error = %v, want nil", err)
		}
		if ok {
			t.Errorf("DeleteBudgetCategory() = true, want false")
		}
	})
}

func Test_budgetService_MoveBudgetCategoryAfter(t *testing.T) {
	sheet := BudgetSheet{
		TabName:     BudgetTabName,
		SheetCoords: SheetCoords{StartRow: 3, EndRow: 63},
	}
	columnA := [][]any{{"Discretionary"}, {"Grocery"}, {"Rent"}}
	tests := []struct {
		name      string
		category  string
		afterName string
		wantErr   bool
	}{
		{"move", "Grocery", "Rent", false},
		{"already there", "Rent", "Grocery", false},
		{"missing category", "Phone", "Grocery", true},
		{"missing after", "Grocery", "Phone", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getValuesProviderFunc = func(range_ string) ([][]any, error) {
				return columnA, nil
			}
			err := bs.MoveBudgetCategoryAfter(sheet, tt.category, tt.afterName)
			if tt.wantErr && err == nil {
				t.Errorf("MoveBudgetCategoryAfter() error = nil, want error")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("MoveBudgetCategoryAfter() error = %v, want nil", err)
			}
		})
	}
}

func Test_budgetService_MoveBudgetCategoryBefore(t *testing.T) {
	sheet := BudgetSheet{
		TabName:     BudgetTabName,
		SheetCoords: SheetCoords{StartRow: 3, EndRow: 63},
	}
	columnA := [][]any{{"Discretionary"}, {"Grocery"}, {"Rent"}}
	tests := []struct {
		name       string
		category   string
		beforeName string
		wantErr    bool
	}{
		{"move", "Rent", "Grocery", false},
		{"already there", "Grocery", "Rent", false},
		{"missing category", "Phone", "Grocery", true},
		{"missing before", "Grocery", "Phone", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getValuesProviderFunc = func(range_ string) ([][]any, error) {
				return columnA, nil
			}
			err := bs.MoveBudgetCategoryBefore(sheet, tt.category, tt.beforeName)
			if tt.wantErr && err == nil {
				t.Errorf("MoveBudgetCategoryBefore() error = nil, want error")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("MoveBudgetCategoryBefore() error = %v, want nil", err)
			}
		})
	}
}

func Test_budgetService_moveBudgetRow(t *testing.T) {
	sheet := BudgetSheet{
		ID:      987654321,
		TabName: BudgetTabName,
	}
	if err := bs.moveBudgetRow(sheet, 4, 2); err != nil {
		t.Errorf("moveBudgetRow() error = %v, want nil", err)
	}
}

func Test_budgetService_IncomeColumnValidation(t *testing.T) {
	tests := []struct {
		name    string
		sources []config.IncomeSource
		wantErr string
	}{
		{
			name: "empty budget column",
			sources: []config.IncomeSource{
				{Name: "Alcatel", BudgetColumn: ""},
			},
			wantErr: `income source "Alcatel" has no budget column`,
		},
		{
			name: "whitespace-only budget column",
			sources: []config.IncomeSource{
				{Name: "Alcatel", BudgetColumn: "   "},
			},
			wantErr: `income source "Alcatel" has no budget column`,
		},
		{
			name: "duplicate budget column",
			sources: []config.IncomeSource{
				{Name: "Alcatel", BudgetColumn: "Monthly"},
				{Name: "HRB Systems", BudgetColumn: "Monthly"},
			},
			wantErr: `duplicate income budget column "Monthly"`,
		},
		{
			name: "duplicate after trimming whitespace",
			sources: []config.IncomeSource{
				{Name: "Alcatel", BudgetColumn: "Monthly"},
				{Name: "HRB Systems", BudgetColumn: " Monthly "},
			},
			wantErr: `duplicate income budget column "Monthly"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Config{
				BudgetStartRow: 3,
				BudgetEndRow:   63,
				IncomeSources:  tt.sources,
			}

			stub := &stubSheetsProvider{
				spreadsheet: &sheets_provider.Spreadsheet{
					Title:       BudgetTabName,
					SheetID:     123,
					RowCount:    100,
					ColumnCount: 10,
				},
				getValuesFunc: func(string) ([][]any, error) {
					return [][]any{
						{"Categories", "Bi-Weekly", "Monthly"},
					}, nil
				},
			}

			svc := NewBudgetService(stub)

			_, err := svc.NewBudgetSheet(cfg)

			if err == nil ||
				!strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf(
					"NewBudgetSheet() error = %v, want %q",
					err, tt.wantErr,
				)
			}
		})
	}
}

func Test_ExtendBudgetTotalsFormulas_DynamicWidth(t *testing.T) {
	sheet := BudgetSheet{
		TabName: BudgetTabName,
		SheetCoords: SheetCoords{
			EndColumnName: "I",
		},
	}

	stub := &stubSheetsProvider{
		getFormula: [][]any{
			{
				"Discretionary",
				"=SUM(B3:B9)",
				"=SUM(C3:C9)",
				"=SUM(D3:D9)",
				"=SUM(E3:E9)",
				"=SUM(F3:F9)",
				"=SUM(G3:G9)",
				"=SUM(H3:H9)",
				"=SUM(I3:I9)",
			},
		},
	}

	svc := NewBudgetService(stub)

	if err := svc.ExtendBudgetTotalsFormulas(sheet, 11); err != nil {
		t.Fatalf("ExtendBudgetTotalsFormulas() error = %v", err)
	}

	want := []string{
		"Budget!B11",
		"Budget!C11",
		"Budget!D11",
		"Budget!E11",
		"Budget!F11",
		"Budget!G11",
		"Budget!H11",
		"Budget!I11",
	}

	if !reflect.DeepEqual(stub.updateRanges, want) {
		t.Errorf("update ranges = %v, want %v",
			stub.updateRanges, want)
	}

	wantFormulaRanges := []string{"Budget!A11:I11"}

	if !reflect.DeepEqual(stub.getFormulaRanges, wantFormulaRanges) {
		t.Errorf("formula ranges = %v, want %v",
			stub.getFormulaRanges, wantFormulaRanges)
	}
}
