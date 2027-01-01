package gamble

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
)

const (
	diceRollRegex = `^(\d*)d(\d+)(([+-]\d{1,6})+)?$`
	modifierRegex = `[+-]?\d+`

	// These limits keep the output short enough for a Discord message, and the total from overflowing.
	maxInputLength = 100
	maxRolls       = 100
	maxSides       = 1000
)

// errDice is returned when the number of dice is out of range.
var errDice = fmt.Errorf("gamble: number of dice must be from 1 to %d", maxRolls)

// Roll parses standard dice notation (for example "2d6", "d20" or "3d8+2-1") and rolls the dice.
// A bare number is treated as the number of sides on a single die.
// It returns a readable breakdown of the rolls and modifiers, and the total.
func Roll(input string) (string, int, error) {
	if len(input) > maxInputLength {
		return "", 0, fmt.Errorf("gamble: input is longer than %d characters", maxInputLength)
	}

	formattedInput := strings.ToLower(strings.ReplaceAll(input, " ", ""))
	if num, err := strconv.Atoi(formattedInput); err == nil {
		formattedInput = fmt.Sprintf("d%d", num)
	}

	matches := regexp.MustCompile(diceRollRegex).FindStringSubmatch(formattedInput)
	if len(matches) < 1 {
		return "", 0, errors.New("gamble: use a format like `2d6+3`")
	}

	// The number of rolls is optional
	rollCount := 1
	if matches[1] != "" {
		var err error
		rollCount, err = strconv.Atoi(matches[1])
		if err != nil {
			return "", 0, errDice
		}
	}
	if rollCount < 1 || rollCount > maxRolls {
		return "", 0, errDice
	}

	sides, err := strconv.Atoi(matches[2])
	if err != nil || sides < 1 || sides > maxSides {
		return "", 0, fmt.Errorf("gamble: number of sides must be from 1 to %d", maxSides)
	}

	modifiers := matches[3]
	modifier, err := evaluateModifiers(modifiers)
	if err != nil {
		return "", 0, fmt.Errorf("gamble: invalid modifier: %w", err)
	}

	totalRoll := 0
	var rolls []int
	for range rollCount {
		roll := rand.IntN(sides) + 1
		rolls = append(rolls, roll)
		totalRoll += roll
	}
	result := totalRoll + modifier

	var rollStrings []string
	for _, roll := range rolls {
		rollStrings = append(rollStrings, "("+strconv.Itoa(roll)+")")
	}
	rollOutput := strings.Join(rollStrings, " + ")
	if modifiers != "" {
		modifierTerms := regexp.MustCompile(modifierRegex).FindAllString(modifiers, -1)
		for _, modifierTerm := range modifierTerms {
			if string(modifierTerm[0]) == "+" {
				modifierTerm = modifierTerm[1:]
			}
			rollOutput += " + (" + modifierTerm + ")"
		}
	}

	return rollOutput, result, nil
}

// evaluateModifiers returns the sum of the modifiers, for example 1 for "+2-1".
func evaluateModifiers(modifiers string) (int, error) {
	if modifiers == "" {
		return 0, nil
	}

	terms := regexp.MustCompile(modifierRegex).FindAllString(modifiers, -1)
	total := 0

	for _, term := range terms {
		value, err := strconv.Atoi(term)
		if err != nil {
			return 0, err
		}
		total += value
	}

	return total, nil
}
