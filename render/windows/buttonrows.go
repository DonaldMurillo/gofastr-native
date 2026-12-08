package windows

// buttonRows places count buttons, each size wide with gap between them,
// in rows that fit room: as many a row as fit, in order, each row aligned
// to the right. It returns each button's left edge within room and its
// row.
func buttonRows(count, room, size, gap int) (lefts, rows []int) {
	perRow := max(1, (room+gap)/(size+gap))
	for i := range count {
		row := i / perRow
		inRow := min(perRow, count-row*perRow)
		lefts = append(lefts, max(0, room-inRow*(size+gap)+gap)+(i%perRow)*(size+gap))
		rows = append(rows, row)
	}
	return lefts, rows
}
