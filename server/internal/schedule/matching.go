package schedule

import (
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// MatchLevel distinguishes how strongly two members' courses are related.
//
// The levels exist because treating "same course title" as "we attend
// together" would be wrong: two different teaching classes of the same course
// can meet at different times, and a shared title alone proves nothing.
type MatchLevel string

const (
	// MatchConfirmed means the same teaching class, or a manually confirmed pair.
	MatchConfirmed MatchLevel = "CONFIRMED"
	// MatchSameCourse means the same course code but a different or unknown
	// teaching class — the same material, not necessarily the same room.
	MatchSameCourse MatchLevel = "SAME_COURSE"
	// MatchProbable means no reliable identifier, but several weaker signals agree.
	MatchProbable MatchLevel = "PROBABLE"
	// MatchTitleOnly means only the title matched.
	MatchTitleOnly MatchLevel = "TITLE_ONLY"
)

// CourseRef identifies one course together with its owner.
type CourseRef struct {
	OwnerID string
	Course  StoredCourse
}

// CourseMatch is one detected relationship.
type CourseMatch struct {
	Level     MatchLevel `json:"level"`
	MemberIDs []string   `json:"member_ids"`
	CourseIDs []string   `json:"course_ids"`
	Title     string     `json:"title"`
	Evidence  []string   `json:"evidence"`
}

// FindMatches classifies relationships between courses across members.
//
// Rules follow the contract's four levels exactly:
//   - identical course code AND teaching class => confirmed same class
//   - identical course code, different class   => same course, not same class
//   - no reliable id but title, teacher and overlapping valid meeting times agree
//     => probable (needs human confirmation)
//   - only the title matches => not auto-labelled
func FindMatches(courses []CourseRef) []CourseMatch {
	byClass := map[string][]CourseRef{}
	byCode := map[string][]CourseRef{}
	byTitle := map[string][]CourseRef{}

	for _, ref := range courses {
		if k := classKey(ref.Course); k != "" {
			byClass[k] = append(byClass[k], ref)
		}
		if k := codeKey(ref.Course); k != "" {
			byCode[k] = append(byCode[k], ref)
		}
		if k := normalizeTitle(ref.Course.Title); k != "" {
			byTitle[k] = append(byTitle[k], ref)
		}
	}

	out := []CourseMatch{}
	seenT := map[string]bool{}
	markSeen := func(kind, key string) bool {
		full := kind + "|" + key
		if seenT[full] {
			return false
		}
		seenT[full] = true
		return true
	}

	// Level 1 and 2: driven by the stable course/class codes.
	codeKeys := sortedKeys(byCode)
	for _, k := range codeKeys {
		refs := byCode[k]
		groups := groupByDistinctOwner(refs)
		if len(groups) < 2 {
			continue
		}
		// Within one course code, separate the confirmed classes from the rest.
		classGroups := groupByClass(refs)
		for _, ck := range sortedKeys(classGroups) {
			grp := classGroups[ck]
			owners := distinctOwners(grp)
			if len(owners) < 2 {
				continue
			}
			if !markSeen("class", ck) {
				continue
			}
			out = append(out, CourseMatch{
				Level:     MatchConfirmed,
				MemberIDs: owners,
				CourseIDs: courseIDs(grp),
				Title:     grp[0].Course.Title,
				Evidence:  []string{"课程代码与教学班代码一致"},
			})
		}
		// Remaining courses under this code that were not part of a confirmed class.
		var leftovers []CourseRef
		for _, r := range refs {
			if ck := classKey(r.Course); ck != "" {
				if seenT["class|"+ck] {
					continue
				}
			}
			leftovers = append(leftovers, r)
		}
		if len(distinctOwners(leftovers)) >= 2 && markSeen("code", k) {
			out = append(out, CourseMatch{
				Level:     MatchSameCourse,
				MemberIDs: distinctOwners(leftovers),
				CourseIDs: courseIDs(leftovers),
				Title:     leftovers[0].Course.Title,
				Evidence:  []string{"课程代码一致，教学班不同或未知"},
			})
		}
	}

	// Level 3: no shared code, but title + teacher + overlapping valid times.
	titleKeys := sortedKeys(byTitle)
	for _, k := range titleKeys {
		refs := byTitle[k]
		owners := distinctOwners(refs)
		if len(owners) < 2 {
			continue
		}
		// If any pair already matched by code, the weaker signal adds nothing.
		alreadyMatched := false
		for _, r := range refs {
			if ck := classKey(r.Course); ck != "" && seenT["class|"+ck] {
				alreadyMatched = true
				break
			}
			if ck := codeKey(r.Course); ck != "" && seenT["code|"+ck] {
				alreadyMatched = true
				break
			}
		}
		if alreadyMatched {
			continue
		}
		if ok, evidence := probableEvidence(refs); ok && markSeen("probable", k) {
			out = append(out, CourseMatch{
				Level:     MatchProbable,
				MemberIDs: owners,
				CourseIDs: courseIDs(refs),
				Title:     refs[0].Course.Title,
				Evidence:  evidence,
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return levelRank(out[i].Level) < levelRank(out[j].Level)
		}
		return out[i].Title < out[j].Title
	})
	return out
}

func levelRank(l MatchLevel) int {
	switch l {
	case MatchConfirmed:
		return 0
	case MatchSameCourse:
		return 1
	case MatchProbable:
		return 2
	default:
		return 3
	}
}

// probableEvidence requires several independent weak signals to agree before
// suggesting two courses might be the same class.
func probableEvidence(refs []CourseRef) (bool, []string) {
	byOwner := map[string][]StoredCourse{}
	for _, r := range refs {
		byOwner[r.OwnerID] = append(byOwner[r.OwnerID], r.Course)
	}
	if len(byOwner) < 2 {
		return false, nil
	}
	owners := sortedKeys(byOwner)

	for i := 0; i < len(owners); i++ {
		for j := i + 1; j < len(owners); j++ {
			for _, a := range byOwner[owners[i]] {
				for _, b := range byOwner[owners[j]] {
					// Teacher must agree and both must have one.
					ta, tb := teacherKey(a.Teacher), teacherKey(b.Teacher)
					if ta == "" || ta != tb {
						continue
					}
					// Times must genuinely overlap on at least one day, with a
					// shared week. Simply sharing a weekday is not enough.
					if !meetingsOverlap(a.Meetings, b.Meetings) {
						continue
					}
					return true, []string{
						"课程名一致（规范化后）",
						"教师一致：" + a.Teacher,
						"存在周次与实际时段都重合的课程实例",
					}
				}
			}
		}
	}
	return false, nil
}

// meetingsOverlap reports whether two courses meet at the same time in a
// shared week. Location conflict is treated as evidence *against* a match.
func meetingsOverlap(a, b []StoredMeeting) bool {
	for _, ma := range a {
		for _, mb := range b {
			if ma.Weekday != mb.Weekday {
				continue
			}
			if !ma.OverlapsInterval(mb) {
				continue
			}
			if !weeksIntersect(ma.Weeks, mb.Weeks) {
				continue
			}
			// If both name a location and they differ, the same class is
			// unlikely; require other evidence rather than guessing.
			if ma.Location != "" && mb.Location != "" &&
				!strings.EqualFold(strings.TrimSpace(ma.Location), strings.TrimSpace(mb.Location)) {
				continue
			}
			return true
		}
	}
	return false
}

// OverlapsInterval compares two meetings as half-open time ranges.
func (m StoredMeeting) OverlapsInterval(o StoredMeeting) bool {
	return m.StartMinute < o.EndMinute && o.StartMinute < m.EndMinute
}

func weeksIntersect(a, b []int) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := make(map[int]struct{}, len(a))
	for _, w := range a {
		set[w] = struct{}{}
	}
	for _, w := range b {
		if _, ok := set[w]; ok {
			return true
		}
	}
	return false
}

// classKey identifies a specific teaching class.
func classKey(c StoredCourse) string {
	code := strings.TrimSpace(c.CourseCode)
	section := strings.TrimSpace(c.SectionCode)
	if code == "" || section == "" {
		return ""
	}
	return strings.ToUpper(code) + "/" + strings.ToUpper(section)
}

func codeKey(c StoredCourse) string {
	code := strings.TrimSpace(c.CourseCode)
	if code == "" {
		return ""
	}
	return strings.ToUpper(code)
}

// normalizeTitle applies only conservative normalisation.
//
// The contract warns against aggressive clean-up: stripping a meaningful
// suffix such as "实验" or "（经管类）" would merge genuinely different
// courses, so only width, case and punctuation are normalised here.
func normalizeTitle(t string) string {
	t = norm.NFKC.String(t)
	var b strings.Builder
	for _, r := range t {
		if unicode.IsSpace(r) {
			continue
		}
		if unicode.IsPunct(r) || unicode.IsSymbol(r) {
			// Keep bracketed qualifiers' content but drop the brackets, so
			// "学术英语（经管类）" and "学术英语(经管类)" compare equal.
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// teacherKey normalises a teacher string for comparison.
//
// The source publishes teachers as "姓名(工号)" and may list several names for
// one class, so the parentheses are removed and the names are sorted to make
// the comparison order-independent.
func teacherKey(t string) string {
	t = norm.NFKC.String(t)
	var b strings.Builder
	for _, r := range t {
		if unicode.IsSpace(r) || r == '(' || r == ')' || r == '（' || r == '）' {
			continue
		}
		if unicode.IsDigit(r) {
			// Staff numbers are ignored: the same teacher may be listed with
			// or without one.
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	s := b.String()
	if s == "" {
		return ""
	}
	// Sort the individual names so "示例丏老师示例丈老师" and "示例丈老师示例丏老师" agree.
	runes := []rune(s)
	sort.Slice(runes, func(i, j int) bool { return runes[i] < runes[j] })
	return string(runes)
}

func distinctOwners(refs []CourseRef) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range refs {
		if !seen[r.OwnerID] {
			seen[r.OwnerID] = true
			out = append(out, r.OwnerID)
		}
	}
	sort.Strings(out)
	return out
}

func courseIDs(refs []CourseRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Course.ID)
	}
	sort.Strings(out)
	return out
}

func groupByDistinctOwner(refs []CourseRef) [][]CourseRef {
	byOwner := map[string][]CourseRef{}
	for _, r := range refs {
		byOwner[r.OwnerID] = append(byOwner[r.OwnerID], r)
	}
	out := make([][]CourseRef, 0, len(byOwner))
	for _, k := range sortedKeys(byOwner) {
		out = append(out, byOwner[k])
	}
	return out
}

func groupByClass(refs []CourseRef) map[string][]CourseRef {
	out := map[string][]CourseRef{}
	for _, r := range refs {
		if k := classKey(r.Course); k != "" {
			out[k] = append(out[k], r)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
