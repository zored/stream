int wifi_power(void);
int wifi_requires_menu(void);
char *wifi_menu(const char *ssid, char **current, char **failure);
int wifi_set_power(int on);
int wifi_ssid(char **ssid);
char *wifi_list(int fresh, char **err);
char *wifi_join(const char *ssid, int recovery);
extern int wifi_may_recover(void);
