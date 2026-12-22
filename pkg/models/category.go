package models

type Category string

const (
	CategoryNeedsResponse Category = "needs_response"
	CategoryPersonal      Category = "personal"
	CategoryMarketing     Category = "marketing"
	CategoryNewsletter    Category = "newsletter"
	CategoryTransactional Category = "transactional"
	CategoryNotification  Category = "notification"
	CategorySpam          Category = "spam"
)
