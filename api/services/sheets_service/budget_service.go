package sheets_service

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"register/pkg/config"
	"register/pkg/models"

	"google.golang.org/api/sheets/v4"
)

// BudgetEntry represents a category and its allocation
// amounts by income source's Budget column.
type BudgetEntry struct {
	Category    string
	Allocations map[string]float64
}

type BudgetSheet struct {
	ID            int64
	TabName       string
	SheetCoords   SheetCoords
	BudgetEntries []*BudgetEntry
	CategoriesMap map[string]*BudgetEntry
	IncomeColumns []string
}

func (bs *BudgetService) NewBudgetSheet(cfg config.Config) (*BudgetSheet, error) {
	budgetSheet, err := bs.newBudgetSheet(
		cfg, BudgetTabName, cfg.BudgetEndRow,
	)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)

	for _, source := range cfg.IncomeSources {
		column := strings.TrimSpace(source.BudgetColumn)

		if column == "" {
			return nil, fmt.Errorf(
				"income source %q has no budget column",
				source.Name,
			)
		}

		if seen[column] {
			return nil, fmt.Errorf(
				"duplicate income budget column %q",
				column,
			)
		}

		seen[column] = true

		budgetSheet.IncomeColumns = append(
			budgetSheet.IncomeColumns,
			column,
		)
	}

	return budgetSheet, nil
}

// NewBudgetSheetForTab builds a BudgetSheet for a tab that shares the
// Budget layout but isn't the Budget tab itself — the House Budget tab.
// The read runs to the end of the tab's grid, not cfg.BudgetEndRow: the
// tab has more rows than Budget, and the grid is the honest end.
func (bs *BudgetService) NewBudgetSheetForTab(cfg config.Config, tabName string) (*BudgetSheet, error) {
	return bs.newBudgetSheet(cfg, tabName, 0)
}

func (bs *BudgetService) newBudgetSheet(cfg config.Config, tabName string, endRow int64) (*BudgetSheet, error) {
	budgetSheet := &BudgetSheet{
		TabName: tabName,
		SheetCoords: SheetCoords{
			StartRow: cfg.BudgetStartRow,
			EndRow:   endRow,
			// EndColumnName/Index are detected from the header row below.
		},
	}
	spreadsheet, err := bs.Provider.GetSpreadsheet(tabName)
	if err != nil {
		return nil, fmt.Errorf("unable to retrieve spreadsheet: %w", err)
	}
	if spreadsheet == nil {
		return nil, fmt.Errorf("unable to retrieve spreadsheet: no sheet named %q", tabName)
	}
	budgetSheet.ID = spreadsheet.SheetID
	if budgetSheet.SheetCoords.EndRow == 0 {
		// No fixed end row: read to the end of the tab's grid.
		budgetSheet.SheetCoords.EndRow = spreadsheet.RowCount
	}

	// Detect the rightmost column from the header row so adding columns
	// to the tab doesn't require a code change. We read a generous
	// range (A1:Z1) and find the last non-empty header.
	headerRange := fmt.Sprintf("%s!A1:Z1", tabName)
	values, err := bs.Provider.GetValues(headerRange)
	if err != nil {
		return nil, fmt.Errorf("could not read budget header row for width detection: %w", err)
	}
	if len(values) == 0 || len(values[0]) == 0 {
		return nil, errors.New("no header row found on Budget tab")
	}
	headers := values[0]
	lastIdx := 0
	for i, h := range headers {
		if s := fmt.Sprintf("%v", h); strings.TrimSpace(s) != "" {
			lastIdx = i
		}
	}
	budgetSheet.SheetCoords.EndColumnIndex = int64(lastIdx)
	budgetSheet.SheetCoords.EndColumnName = models.ColumnLetter(lastIdx)
	return budgetSheet, nil
}

// ReadHousingSheet reads the named Budget-format tab (the House Budget
// tab) and returns one HousingCategory per category row: the category name
// and its Monthly amount. Group-totals rows are skipped — they SUM the
// categories above them, so counting one would double-count the group.
// Income rows are skipped too: the tab mirrors the Budget tab, so it still
// carries the Social Security and Taylor House rows, but income comes from
// real transactions (TrailingActuals), not from this tab — counting an
// income row here would inflate the housing total by thousands.
// Rows are read generically, so a category added to the tab later shows
// up with no code change.
func (bs *BudgetService) ReadHousingSheet(tabName string, cfg config.Config) ([]HousingCategory, error) {
	sheet, err := bs.NewBudgetSheetForTab(cfg, tabName)
	if err != nil {
		return nil, err
	}
	sheet.IncomeColumns = []string{"Monthly"}
	sheet, err = bs.ReadBudgetSheet(sheet)
	if err != nil {
		return nil, err
	}
	totals := budgetTotalsNames()
	var housing []HousingCategory
	for _, entry := range sheet.BudgetEntries {
		if totals[strings.ToLower(strings.TrimSpace(entry.Category))] {
			continue
		}
		if isIncomeName(entry.Category, cfg.IncomeSources) {
			continue
		}
		housing = append(housing, HousingCategory{
			Name:    entry.Category,
			Monthly: entry.Allocations["Monthly"],
		})
	}
	return housing, nil
}

// budgetTotalsNames are the Budget tab's group-totals row labels, plus the
// plain "Total" label a hand-built tab might use. They are SUM rows, not
// categories. The labels come from the same group names the Budget code
// already uses (budgetGroupName), so a renamed group stays in step.
func budgetTotalsNames() map[string]bool {
	names := map[string]bool{"total": true}
	for _, color := range []string{models.ColorGreen, models.ColorYellow, models.ColorBlue} {
		if name, ok := budgetGroupName(color); ok {
			names[strings.ToLower(name)] = true
		}
	}
	return names
}

func (bs *BudgetService) ReadBudgetSheet(budgetSheet *BudgetSheet) (*BudgetSheet, error) {
	range_ := fmt.Sprintf("%s!A%d:%s%d", budgetSheet.TabName, budgetSheet.SheetCoords.StartRow, budgetSheet.SheetCoords.EndColumnName, budgetSheet.SheetCoords.EndRow)
	values, err := bs.Provider.GetValues(range_)
	if err != nil {
		return nil, fmt.Errorf("could not get sheet values: %w\n", err)
	}
	if len(values) == 0 {
		return nil, errors.New("no values found")
	}

	decoder, err := bs.budgetHeaderDecoder(*budgetSheet)
	if err != nil {
		return nil, err
	}
	// Fail fast: the columns we read must exist under their expected headers.
	for _, column := range budgetSheet.IncomeColumns {
		if _, err := decoder.require(column); err != nil {
			return nil, fmt.Errorf(
				"invalid budget income column %q: %w",
				column, err,
			)
		}
	}
	var entries []*BudgetEntry
	var categoriesMap = make(map[string]*BudgetEntry)
	for _, values := range values {
		if bs.isEmptyBudgetRow(values) {
			continue
		}
		entry, err := bs.populateBudgetEntry(decoder, values, budgetSheet.IncomeColumns)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		categoriesMap[bs.getBudgetCategory(values)] = entry
	}
	budgetSheet.BudgetEntries = entries
	budgetSheet.CategoriesMap = categoriesMap
	return budgetSheet, nil
}

// BudgetCheckResult is a single line of the budget layout check report.
type BudgetCheckResult struct {
	Ok      bool
	Message string
}

// CheckBudgetLayout validates the Budget tab headers and returns a
// human-readable report. Unlike ReadBudgetSheet (which fails on the first
// problem), this collects all issues so they can be fixed in one pabs.
func (bs *BudgetService) CheckBudgetLayout(budgetSheet BudgetSheet) ([]BudgetCheckResult, error) {
	var results []BudgetCheckResult

	decoder, err := bs.budgetHeaderDecoder(budgetSheet)
	if err != nil {
		return nil, fmt.Errorf("could not read budget headers: %w", err)
	}

	// Validate the configured income allocation columns.
	for _, h := range budgetSheet.IncomeColumns {
		if _, err := decoder.require(h); err != nil {
			results = append(results, BudgetCheckResult{
				Ok:      false,
				Message: fmt.Sprintf("Header %q not found \u2014 did you rename it?", h),
			})
		} else {
			results = append(results, BudgetCheckResult{
				Ok:      true,
				Message: fmt.Sprintf("Header %q found", h),
			})
		}
	}

	return results, nil
}

func (bs *BudgetService) isEmptyBudgetRow(values []any) bool {
	return getStringField(values, 0) == ""
}

func (bs *BudgetService) getBudgetCategory(values []any) string {
	return fmt.Sprintf("%s", values[0])
}

func (bs *BudgetService) populateBudgetEntry(
	decoder *rowDecoder,
	values []any,
	incomeColumns []string,
) (*BudgetEntry, error) {
	category := bs.getBudgetCategory(values)
	allocations := make(map[string]float64, len(incomeColumns))

	for _, column := range incomeColumns {
		if _, err := decoder.require(column); err != nil {
			return nil, err
		}

		amount, err := readDollarsValue(decoder.cell(values, column))
		if err != nil {
			return nil, fmt.Errorf(
				"reading allocation for category %q, column %q: %w",
				category, column, err,
			)
		}

		allocations[column] = amount
	}

	return &BudgetEntry{
		Category:    category,
		Allocations: allocations,
	}, nil
}

// budgetHeaderDecoder reads the Budget tab header row (row 1) and builds a
// name→column decoder from it.
func (bs *BudgetService) budgetHeaderDecoder(budgetSheet BudgetSheet) (*rowDecoder, error) {
	headerRange := fmt.Sprintf("%s!A1:%s1", budgetSheet.TabName, budgetSheet.SheetCoords.EndColumnName)
	values, err := bs.Provider.GetValues(headerRange)
	if err != nil {
		return nil, fmt.Errorf("could not read budget header row: %w", err)
	}
	if len(values) == 0 {
		return nil, errors.New("no header row found on Budget tab")
	}
	return newRowDecoder(values[0])
}

// BudgetRows calls the Google Sheets API and reads the Budget tab to
// obtain all the categories in Column A. It then creates a map[category_name]row_number which is returned.
func (bs *BudgetService) BudgetRows(budgetSheet BudgetSheet) (map[string]int, error) {
	rng := fmt.Sprintf("%s!A%d:A%d", budgetSheet.TabName,
		budgetSheet.SheetCoords.StartRow, budgetSheet.SheetCoords.EndRow)
	values, err := bs.Provider.GetValues(rng)

	if err != nil {
		return nil, fmt.Errorf("could not read budget categories: %w", err)
	}

	rows := make(map[string]int)
	for i, row := range values {
		if len(row) > 0 {
			name := strings.TrimSpace(fmt.Sprintf("%s", row[0]))
			rows[name] = int(budgetSheet.SheetCoords.StartRow) + i
		}
	}
	return rows, nil
}

// BudgetRowFor returns the 1-based sheet row of the Budget category with
// the given name, or false if the tab has no such row. Reads fresh: the
// columns CLI is short-lived and the tab may have been edited by hand.
func (bs *BudgetService) BudgetRowFor(budgetSheet BudgetSheet, name string) (int, bool, error) {
	rng := fmt.Sprintf("%s!A%d:A%d", budgetSheet.TabName,
		budgetSheet.SheetCoords.StartRow, budgetSheet.SheetCoords.EndRow)
	values, err := bs.Provider.GetValues(rng)
	if err != nil {
		return 0, false, fmt.Errorf("could not read budget categories: %w", err)
	}
	for i, row := range values {
		if len(row) > 0 && strings.TrimSpace(fmt.Sprintf("%s", row[0])) == name {
			return int(budgetSheet.SheetCoords.StartRow) + i, true, nil
		}
	}
	return 0, false, nil
}

// --- Budget tab category surgery (Phase 6.5) -------------------------------
// The columns CLI keeps the Budget tab in step with the Register columns:
// the salary fan-out reads budget rows by name, so a register category with
// no budget row silently stops receiving allocations.

// budgetGroupName maps a register column color to the label of the Budget
// group whose totals row ends its block.
func budgetGroupName(color string) (string, bool) {
	switch color {
	case models.ColorGreen:
		return "Discretionary", true
	case models.ColorYellow:
		return "Non-Discretionary", true
	case models.ColorBlue:
		return "Savings Categories", true
	}
	return "", false
}

// BudgetEntryFor returns the Weekly/Monthly allocations of the named
// Budget category.
func (bs *BudgetService) BudgetEntryFor(budgetSheet BudgetSheet, name string) (*BudgetEntry, bool, error) {
	row, found, err := bs.BudgetRowFor(budgetSheet, name)
	if err != nil || !found {
		return nil, found, err
	}
	rng := fmt.Sprintf("%s!A%d:%s%d", budgetSheet.TabName, row,
		budgetSheet.SheetCoords.EndColumnName, row)
	values, err := bs.Provider.GetValues(rng)
	if err != nil {
		return nil, false, fmt.Errorf("could not read budget row %d: %w", row, err)
	}
	if len(values) == 0 {
		return nil, false, nil
	}
	decoder, err := bs.budgetHeaderDecoder(budgetSheet)
	if err != nil {
		return nil, false, err
	}
	entry, err := bs.populateBudgetEntry(decoder, values[0], budgetSheet.IncomeColumns)
	if err != nil {
		return nil, false, err
	}
	return entry, true, nil
}

// RenameBudgetCategory renames the Budget row of a category. Reports
// whether a row existed (payoff columns have none).
func (bs *BudgetService) RenameBudgetCategory(budgetSheet BudgetSheet, oldName, newName string) (bool, error) {
	row, found, err := bs.BudgetRowFor(budgetSheet, oldName)
	if err != nil || !found {
		return found, err
	}
	rng := fmt.Sprintf("%s!A%d", budgetSheet.TabName, row)
	if _, err := bs.Provider.Update(rng, &sheets.ValueRange{Values: [][]any{{newName}}}); err != nil {
		return false, fmt.Errorf("could not rename budget row %d: %w", row, err)
	}
	return true, nil
}

// InsertBudgetCategory adds a zeroed Budget row for a new register
// category: inside its color group, at insertRow when given, otherwise
// just before the group's totals row, with the totals formulas extended
// to cover the new row. insertRow is a 1-based sheet row; 0 means the
// end of the group. The caller computes it from the new register order
// (usually the row after the nearest same-color predecessor).
func (bs *BudgetService) InsertBudgetCategory(budgetSheet BudgetSheet, name, color string, insertRow int) error {
	group, ok := budgetGroupName(color)
	if !ok {
		return fmt.Errorf("no budget group for color %q", color)
	}
	totalsRow, found, err := bs.BudgetRowFor(budgetSheet, group)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("budget tab has no %q totals row to insert before", group)
	}
	if insertRow == 0 {
		insertRow = totalsRow
	}
	if insertRow < int(budgetSheet.SheetCoords.StartRow) || insertRow > totalsRow {
		return fmt.Errorf("budget insert row %d is outside the %q group (rows %d-%d)",
			insertRow, group, budgetSheet.SheetCoords.StartRow, totalsRow)
	}

	insertReq := &sheets.BatchUpdateSpreadsheetRequest{
		Requests: []*sheets.Request{{
			InsertDimension: &sheets.InsertDimensionRequest{
				Range: &sheets.DimensionRange{
					SheetId:    budgetSheet.ID,
					Dimension:  "ROWS",
					StartIndex: int64(insertRow - 1),
					EndIndex:   int64(insertRow),
				},
				InheritFromBefore: true,
			},
		}},
	}
	if _, err := bs.Provider.BatchUpdate(insertReq); err != nil {
		return fmt.Errorf("could not insert budget row: %w", err)
	}

	// the new row sits at insertRow; label it
	rng := fmt.Sprintf("%s!A%d", budgetSheet.TabName, insertRow)
	if _, err := bs.Provider.Update(rng, &sheets.ValueRange{Values: [][]any{{name}}}); err != nil {
		return fmt.Errorf("could not label budget row %d: %w", insertRow, err)
	}

	totalsRow = totalsRow + 1
	if err := bs.ExtendBudgetTotalsFormulas(budgetSheet, totalsRow); err != nil {
		return fmt.Errorf("budget totals formulas extended failed: %w", err)
	}
	return nil
}

// ExtendBudgetTotalsFormulas extends any SUM ranges in the totalsRow
// that end at the group's old last row (totalsRow-2) to include
// the new row (totalsRow - 1) — Sheets does not widen a range for a row inserted
// immediately above its formula.
func (bs *BudgetService) ExtendBudgetTotalsFormulas(budgetSheet BudgetSheet, totalsRow int) error {
	//frng := fmt.Sprintf("%s!A%d:G%d", budgetSheet.TabName, totalsRow, totalsRow)
	frng := fmt.Sprintf("%s!A%d:%s%d",
		budgetSheet.TabName,
		totalsRow,
		budgetSheet.SheetCoords.EndColumnName,
		totalsRow,
	)
	values, err := bs.Provider.GetFormula(frng)
	if err != nil {
		return fmt.Errorf("could not read budget totals row: %w", err)
	}
	if len(values) == 0 {
		return nil
	}
	for j, cell := range values[0] {
		formula, ok := cell.(string)
		if !ok || !strings.HasPrefix(formula, "=") {
			continue
		}
		extended, changed := extendRangeEnd(formula, totalsRow-2, totalsRow-1)
		if !changed {
			continue
		}
		cellRef := fmt.Sprintf("%s!%s%d", budgetSheet.TabName,
			models.ColumnLetter(j+1), totalsRow)
		if _, err := bs.Provider.Update(cellRef, &sheets.ValueRange{Values: [][]any{{extended}}}); err != nil {
			return fmt.Errorf("could not extend budget totals formula at %s: %w", cellRef, err)
		}
	}
	return nil
}

// DeleteBudgetCategory removes the Budget row of a category. Reports
// whether a row existed. Deleting inside the group's SUM range is safe:
// Sheets shrinks the range itself.
func (bs *BudgetService) DeleteBudgetCategory(budgetSheet BudgetSheet, name string) (bool, error) {
	row, found, err := bs.BudgetRowFor(budgetSheet, name)
	if err != nil || !found {
		return found, err
	}
	deleteReq := &sheets.BatchUpdateSpreadsheetRequest{
		Requests: []*sheets.Request{{
			DeleteDimension: &sheets.DeleteDimensionRequest{
				Range: &sheets.DimensionRange{
					SheetId:    budgetSheet.ID,
					Dimension:  "ROWS",
					StartIndex: int64(row - 1),
					EndIndex:   int64(row),
				},
			},
		}},
	}
	if _, err := bs.Provider.BatchUpdate(deleteReq); err != nil {
		return false, fmt.Errorf("could not delete budget row %d: %w", row, err)
	}
	return true, nil
}

// MoveBudgetCategoryAfter moves the Budget row of name so it sits
// immediately after the Budget row of afterName. The caller is
// responsible for keeping the row inside its color group.
func (bs *BudgetService) MoveBudgetCategoryAfter(budgetSheet BudgetSheet, name, afterName string) error {
	row, found, err := bs.BudgetRowFor(budgetSheet, name)
	if err != nil || !found {
		if !found {
			return fmt.Errorf("no budget row for %q", name)
		}
		return err
	}
	afterRow, found, err := bs.BudgetRowFor(budgetSheet, afterName)
	if err != nil || !found {
		if !found {
			return fmt.Errorf("no budget row for %q", afterName)
		}
		return err
	}
	if row == afterRow+1 {
		return nil // already there
	}
	return bs.moveBudgetRow(budgetSheet, row, afterRow)
}

// MoveBudgetCategoryBefore moves the Budget row of name so it sits
// immediately above the Budget row of beforeName.
func (bs *BudgetService) MoveBudgetCategoryBefore(budgetSheet BudgetSheet, name, beforeName string) error {
	row, found, err := bs.BudgetRowFor(budgetSheet, name)
	if err != nil || !found {
		if !found {
			return fmt.Errorf("no budget row for %q", name)
		}
		return err
	}
	beforeRow, found, err := bs.BudgetRowFor(budgetSheet, beforeName)
	if err != nil || !found {
		if !found {
			return fmt.Errorf("no budget row for %q", beforeName)
		}
		return err
	}
	if row == beforeRow-1 {
		return nil // already there
	}
	return bs.moveBudgetRow(budgetSheet, row, beforeRow-1)
}

// moveBudgetRow relocates the 1-based Budget row to the given
// MoveDimension destination (pre-removal coordinates).
func (bs *BudgetService) moveBudgetRow(budgetSheet BudgetSheet, row, destinationIndex int) error {
	moveReq := &sheets.BatchUpdateSpreadsheetRequest{
		Requests: []*sheets.Request{{
			MoveDimension: &sheets.MoveDimensionRequest{
				Source: &sheets.DimensionRange{
					SheetId:    budgetSheet.ID,
					Dimension:  "ROWS",
					StartIndex: int64(row - 1),
					EndIndex:   int64(row),
				},
				DestinationIndex: int64(destinationIndex),
			},
		}},
	}
	if _, err := bs.Provider.BatchUpdate(moveReq); err != nil {
		return fmt.Errorf("could not move budget row %d: %w", row, err)
	}
	return nil
}

// rangeRef matches a cell range like D3:D8 or $D$3:$D$8 inside a formula.
var rangeRef = regexp.MustCompile(`(\$?[A-Za-z]+\$?)(\d+):(\$?[A-Za-z]+\$?)(\d+)`)

// extendRangeEnd rewrites every range in a formula whose end row is
// oldEnd so it ends at newEnd instead — how a group totals formula grows
// to include a freshly inserted category row.
func extendRangeEnd(formula string, oldEnd, newEnd int) (string, bool) {
	changed := false
	out := rangeRef.ReplaceAllStringFunc(formula, func(m string) string {
		parts := rangeRef.FindStringSubmatch(m)
		end, err := strconv.Atoi(parts[4])
		if err != nil || end != oldEnd {
			return m
		}
		changed = true
		return parts[1] + parts[2] + ":" + parts[3] + strconv.Itoa(newEnd)
	})
	return out, changed
}
