package schedule

import (
	"testing"
)

func course(id, owner, code, section, title, teacher string, meetings ...StoredMeeting) CourseRef {
	return CourseRef{
		OwnerID: owner,
		Course: StoredCourse{
			ID: id, CourseCode: code, SectionCode: section,
			Title: title, Teacher: teacher, Meetings: meetings,
		},
	}
}

// TestConfirmedMatchRequiresSameTeachingClass is the rule that keeps the app
// from telling people they attend a class together when they do not.
func TestConfirmedMatchRequiresSameTeachingClass(t *testing.T) {
	matches := FindMatches([]CourseRef{
		course("c1", "a", "CME2306", "CME230602", "机械原理", "示例下老师(90011)"),
		course("c2", "b", "CME2306", "CME230602", "机械原理", "示例下老师(90011)"),
	})
	if len(matches) != 1 {
		t.Fatalf("expected 1 match, got %d: %+v", len(matches), matches)
	}
	if matches[0].Level != MatchConfirmed {
		t.Fatalf("level = %s, want CONFIRMED", matches[0].Level)
	}
	if len(matches[0].MemberIDs) != 2 {
		t.Fatalf("expected both members, got %v", matches[0].MemberIDs)
	}
}

func TestSameCourseDifferentClassIsNotTogether(t *testing.T) {
	// Same course code, different teaching class: same material, but the app
	// must not claim they attend the same session.
	matches := FindMatches([]CourseRef{
		course("c1", "a", "CME2306", "CME230602", "机械原理", "示例下老师(90011)"),
		course("c2", "b", "CME2306", "CME230603", "机械原理", "示例下老师(90011)"),
	})
	if len(matches) != 1 {
		t.Fatalf("expected 1 match, got %d: %+v", len(matches), matches)
	}
	if matches[0].Level != MatchSameCourse {
		t.Fatalf("level = %s, want SAME_COURSE", matches[0].Level)
	}
}

func TestThreeMembersSameClassFormOneGroup(t *testing.T) {
	matches := FindMatches([]CourseRef{
		course("c1", "a", "CMA2101", "CMA210124", "马克思主义基本原理", "示例三老师(90009)"),
		course("c2", "b", "CMA2101", "CMA210124", "马克思主义基本原理", "示例三老师(90009)"),
		course("c3", "c", "CMA2101", "CMA210124", "马克思主义基本原理", "示例三老师(90009)"),
	})
	if len(matches) != 1 {
		t.Fatalf("expected a single group, got %d: %+v", len(matches), matches)
	}
	if len(matches[0].MemberIDs) != 3 {
		t.Fatalf("expected 3 members in one group, got %v", matches[0].MemberIDs)
	}
	if matches[0].Level != MatchConfirmed {
		t.Fatalf("level = %s, want CONFIRMED", matches[0].Level)
	}
}

// TestProbableMatchNeedsTeacherAndRealTimeOverlap guards against the weakest
// signal being over-interpreted: a shared title alone proves nothing.
func TestProbableMatchNeedsTeacherAndRealTimeOverlap(t *testing.T) {
	// Same title and teacher, genuinely overlapping time => probable.
	overlapping := FindMatches([]CourseRef{
		course("c1", "a", "", "", "电工学(电子技术)", "示例万老师(90007)",
			StoredMeeting{Weekday: 1, StartMinute: 540, EndMinute: 635, Weeks: []int{1, 2, 3}}),
		course("c2", "b", "", "", "电工学(电子技术)", "示例万老师(90007)",
			StoredMeeting{Weekday: 1, StartMinute: 540, EndMinute: 635, Weeks: []int{2, 3, 4}}),
	})
	if len(overlapping) != 1 || overlapping[0].Level != MatchProbable {
		t.Fatalf("expected one probable match, got %+v", overlapping)
	}

	// Same title, different teacher => not even probable.
	differentTeacher := FindMatches([]CourseRef{
		course("c1", "a", "", "", "电工学(电子技术)", "示例万老师(90007)",
			StoredMeeting{Weekday: 1, StartMinute: 540, EndMinute: 635, Weeks: []int{1}}),
		course("c2", "b", "", "", "电工学(电子技术)", "另一位老师(99999)",
			StoredMeeting{Weekday: 1, StartMinute: 540, EndMinute: 635, Weeks: []int{1}}),
	})
	if len(differentTeacher) != 0 {
		t.Fatalf("courses with different teachers matched: %+v", differentTeacher)
	}

	// Same teacher but no shared week => not probable.
	noSharedWeek := FindMatches([]CourseRef{
		course("c1", "a", "", "", "工程实践", "示例丌老师(90012)",
			StoredMeeting{Weekday: 3, StartMinute: 480, EndMinute: 660, Weeks: []int{1, 2}}),
		course("c2", "b", "", "", "工程实践", "示例丌老师(90012)",
			StoredMeeting{Weekday: 3, StartMinute: 480, EndMinute: 660, Weeks: []int{14, 15}}),
	})
	if len(noSharedWeek) != 0 {
		t.Fatalf("courses with no shared week matched: %+v", noSharedWeek)
	}

	// Same teacher and same weekday but disjoint times => not probable.
	disjointTime := FindMatches([]CourseRef{
		course("c1", "a", "", "", "理论力学C", "示例丅老师(90005)",
			StoredMeeting{Weekday: 3, StartMinute: 480, EndMinute: 525, Weeks: []int{1}}),
		course("c2", "b", "", "", "理论力学C", "示例丅老师(90005)",
			StoredMeeting{Weekday: 3, StartMinute: 1080, EndMinute: 1140, Weeks: []int{1}}),
	})
	if len(disjointTime) != 0 {
		t.Fatalf("courses at disjoint times matched: %+v", disjointTime)
	}
}

func TestConflictingLocationsBlockProbableMatch(t *testing.T) {
	matches := FindMatches([]CourseRef{
		course("c1", "a", "", "", "体育(3)", "示例不老师(90013)",
			StoredMeeting{Weekday: 5, StartMinute: 580, EndMinute: 635, Weeks: []int{1}, Location: "高尔夫球场"}),
		course("c2", "b", "", "", "体育(3)", "示例不老师(90013)",
			StoredMeeting{Weekday: 5, StartMinute: 580, EndMinute: 635, Weeks: []int{1}, Location: "游泳馆"}),
	})
	if len(matches) != 0 {
		t.Fatalf("courses in different rooms matched: %+v", matches)
	}
}

func TestTitleOnlyMatchIsNotAutoLabelled(t *testing.T) {
	// Identical titles with no other shared evidence must not appear at all.
	matches := FindMatches([]CourseRef{
		course("c1", "a", "", "", "大学英语", "老师一(11111)",
			StoredMeeting{Weekday: 2, StartMinute: 480, EndMinute: 525, Weeks: []int{1}}),
		course("c2", "b", "", "", "大学英语", "老师二(22222)",
			StoredMeeting{Weekday: 4, StartMinute: 600, EndMinute: 645, Weeks: []int{5}}),
	})
	if len(matches) != 0 {
		t.Fatalf("title-only relationship was auto-labelled: %+v", matches)
	}
}

func TestNormalizeTitleKeepsMeaningfulSuffixes(t *testing.T) {
	// Width and punctuation differ, so these must compare equal.
	if normalizeTitle("学术英语（经管类）") != normalizeTitle("学术英语(经管类)") {
		t.Error("full-width and half-width brackets did not normalise equal")
	}
	// Different qualifiers must NOT collapse together.
	if normalizeTitle("学术英语（经管类）") == normalizeTitle("学术英语（理工类）") {
		t.Error("different course qualifiers were treated as the same course")
	}
	// Theory and lab variants must stay distinct.
	if normalizeTitle("机械原理") == normalizeTitle("机械原理实验") {
		t.Error("lab variant collapsed into the lecture variant")
	}
	// Whitespace and case are not meaningful.
	if normalizeTitle(" Data  Structure ") != normalizeTitle("datastructure") {
		t.Error("whitespace or case affected the comparison")
	}
}

func TestTeacherKeyIgnoresStaffNumbersAndOrder(t *testing.T) {
	a := teacherKey("示例丏老师(90015)示例丈老师(90008)")
	b := teacherKey("示例丈老师(90008)示例丏老师(90015)")
	if a != b {
		t.Errorf("co-teacher order changed the key: %q vs %q", a, b)
	}
	if teacherKey("示例丏老师(90015)") != teacherKey("示例丏老师(99999)") {
		t.Error("staff number affected the teacher key; it should be ignored")
	}
	// Different people must not collide just because numbers are stripped.
	if teacherKey("示例丏老师(90015)") == teacherKey("示例丈老师(90008)") {
		t.Error("distinct teachers produced the same key")
	}
	if teacherKey("") != "" {
		t.Error("empty teacher should produce an empty key")
	}
}

func TestNoMatchWithinOneMember(t *testing.T) {
	// A single member repeating a course must not match against themselves.
	matches := FindMatches([]CourseRef{
		course("c1", "a", "CME2306", "CME230602", "机械原理", "示例下老师(90011)"),
		course("c2", "a", "CME2306", "CME230602", "机械原理", "示例下老师(90011)"),
	})
	if len(matches) != 0 {
		t.Fatalf("member matched their own course: %+v", matches)
	}
}

func TestSingleMemberProducesNoMatches(t *testing.T) {
	matches := FindMatches([]CourseRef{
		course("c1", "a", "CME2306", "CME230602", "机械原理", "示例下老师(90011)"),
	})
	if len(matches) != 0 {
		t.Fatalf("expected no matches with one member, got %+v", matches)
	}
}
