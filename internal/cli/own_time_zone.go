package cli

import "context"

type ownPreferences struct {
	Preferences struct {
		TimeZone *string `json:"time_zone"`
	} `json:"preferences"`
}

func (c *client) addOwnTimeZone(ctx context.Context, payload map[string]any, chatID string) error {
	if !isUserToken(c.token) || payload["to"] == toEveryone {
		return nil
	}
	data, err := c.get(ctx, "me", nil)
	if err != nil {
		return err
	}
	me, err := decode[ownPreferences](data)
	if err != nil || me.Preferences.TimeZone == nil {
		return err
	}
	if chatID != "" {
		scoped, err := c.chatNamesATimeZone(ctx, chatID)
		if err != nil || scoped {
			return err
		}
	}
	payload["time_zone"] = *me.Preferences.TimeZone
	return nil
}

func (c *client) chatNamesATimeZone(ctx context.Context, chatID string) (bool, error) {
	data, err := c.get(ctx, "chats/"+chatID, nil)
	if err != nil {
		return false, err
	}
	detail, err := decode[struct {
		Chat struct {
			Scope *chatScope `json:"scope"`
		} `json:"chat"`
	}](data)
	return err == nil && detail.Chat.Scope != nil && detail.Chat.Scope.TimeZone != nil, err
}
