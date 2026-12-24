package cli

import "github.com/spf13/cobra"

const personalLong = "\nIt reads with your own sign-in from observebase login --browser, never with the saved service-account key."

type ownDashboard struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	FolderTitle string `json:"folder_title"`
	StarredAt   string `json:"starred_at"`
}

type starsBody struct {
	Items []ownDashboard `json:"items"`
}

type homeDashboardBody struct {
	Status    string        `json:"status"`
	Dashboard *ownDashboard `json:"dashboard"`
}

func (a *app) starsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "stars",
		Short: "List the dashboards you pinned to the sidebar, newest first",
		Long:  "stars lists the dashboards you starred, which are the ones pinned to your sidebar, and leaves out what you can no longer see." + personalLong,
		Args:  noArgs,
		RunE:  a.runStars,
	}
}

func (a *app) runStars(cmd *cobra.Command, _ []string) error {
	c, err := a.newUserClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "stars", nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(stars starsBody) error {
		if len(stars.Items) == 0 {
			out.notice("You have pinned no dashboard")
			return nil
		}
		rows := make([][]string, 0, len(stars.Items))
		for _, d := range stars.Items {
			rows = append(rows, []string{text(d.ID), text(d.Title), text(d.FolderTitle), when(d.StarredAt)})
		}
		out.table([]string{"ID", "TITLE", "FOLDER", "PINNED"}, rows)
		return nil
	})
}

func (a *app) homeDashboardCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "home-dashboard",
		Short: "Show the dashboard that opens after you sign in",
		Long:  "home-dashboard shows the dashboard you chose to open after you sign in to the web app." + personalLong,
		Args:  noArgs,
		RunE:  a.runHomeDashboard,
	}
}

func (a *app) runHomeDashboard(cmd *cobra.Command, _ []string) error {
	c, err := a.newUserClient()
	if err != nil {
		return err
	}
	data, err := c.get(cmd.Context(), "me/home-dashboard", nil)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(home homeDashboardBody) error {
		switch {
		case home.Dashboard != nil:
			out.fields([][2]string{{"ID", text(home.Dashboard.ID)}, {"Title", text(home.Dashboard.Title)}, {"Folder", text(home.Dashboard.FolderTitle)}})
		case home.Status == "unreadable":
			out.notice("You chose a home dashboard, but you can no longer see it")
		default:
			out.notice("You have chosen no home dashboard")
		}
		return nil
	})
}
