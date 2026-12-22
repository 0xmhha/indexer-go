package graphql

import (
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/graphql-go/graphql"
)

// WithNotificationService sets the notification service for the schema
func (b *SchemaBuilder) WithNotificationService(service notifications.Service) *SchemaBuilder {
	b.schema.notificationService = service
	return b
}

// WithNotificationQueries adds notification management queries and mutations
func (b *SchemaBuilder) WithNotificationQueries() *SchemaBuilder {
	s := b.schema
	b.addNotificationExpressionCheck()

	// Queries
	b.queries["notificationSettings"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(b.types.notificationSettingType))),
		Description: "List all notification settings",
		Args: graphql.FieldConfigArgument{
			"filter": &graphql.ArgumentConfig{
				Type:        notificationSettingsFilterInputType,
				Description: "Filter options",
			},
		},
		Resolve: requireAPIKey(s.resolveNotificationSettings),
	}
	b.queries["notificationSetting"] = &graphql.Field{
		Type:        b.types.notificationSettingType,
		Description: "Get a notification setting by ID",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Setting identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveNotificationSetting),
	}
	b.queries["notifications"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(b.types.notificationType))),
		Description: "List notifications with optional filtering",
		Args: graphql.FieldConfigArgument{
			"filter": &graphql.ArgumentConfig{
				Type:        notificationsFilterInputType,
				Description: "Filter options",
			},
		},
		Resolve: requireAPIKey(s.resolveNotifications),
	}
	b.queries["notification"] = &graphql.Field{
		Type:        b.types.notificationType,
		Description: "Get a notification by ID",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Notification identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveNotification),
	}
	b.queries["notificationStats"] = &graphql.Field{
		Type:        b.types.notificationStatsType,
		Description: "Get statistics for a notification setting",
		Args: graphql.FieldConfigArgument{
			"settingId": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Setting identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveNotificationStats),
	}
	b.queries["deliveryHistory"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(b.types.deliveryHistoryType))),
		Description: "Get delivery history for a notification",
		Args: graphql.FieldConfigArgument{
			"notificationId": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Notification identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveDeliveryHistory),
	}

	// Mutations
	b.mutations["createNotificationSetting"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.notificationSettingType),
		Description: "Create a new notification setting",
		Args: graphql.FieldConfigArgument{
			"input": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(createNotificationSettingInputType),
				Description: "Setting configuration",
			},
		},
		Resolve: requireAPIKey(s.resolveCreateNotificationSetting),
	}
	b.mutations["updateNotificationSetting"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.notificationSettingType),
		Description: "Update an existing notification setting",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Setting identifier",
			},
			"input": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(updateNotificationSettingInputType),
				Description: "Fields to update",
			},
		},
		Resolve: requireAPIKey(s.resolveUpdateNotificationSetting),
	}
	b.mutations["deleteNotificationSetting"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.Boolean),
		Description: "Delete a notification setting",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Setting identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveDeleteNotificationSetting),
	}
	b.mutations["testNotificationSetting"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.deliveryResultType),
		Description: "Test a notification setting by sending a sample notification",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Setting identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveTestNotificationSetting),
	}
	b.mutations["retryNotification"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.Boolean),
		Description: "Retry a failed notification",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Notification identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveRetryNotification),
	}
	b.mutations["cancelNotification"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.Boolean),
		Description: "Cancel a pending notification",
		Args: graphql.FieldConfigArgument{
			"id": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.ID),
				Description: "Notification identifier",
			},
		},
		Resolve: requireAPIKey(s.resolveCancelNotification),
	}

	return b
}
